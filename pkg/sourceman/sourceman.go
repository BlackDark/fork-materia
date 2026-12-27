package sourceman

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"charm.land/log/v2"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/lock"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/repository"
	"primamateria.systems/materia/pkg/source"
	"primamateria.systems/materia/pkg/source/git"
	"primamateria.systems/materia/pkg/source/local"
	"primamateria.systems/materia/pkg/source/oci"
)

type SourceManConfig struct {
	SourceDir, SourceSubDir, LockDir, RemoteDir string
}

type sourcePlan struct {
	source.Source
	Primary bool
	Name    string // set for remote components
	Opts    *source.SyncOpts
	Report  *source.SyncReport
}

// key identifies the source in reports
func (p sourcePlan) key() string {
	switch {
	case p.Primary:
		return "materia"
	case p.Name != "":
		// multiple remotes can share the same URL, so that isn't enough
		return "remote/" + p.Name
	default:
		return p.String()
	}
}

type SourceReport struct {
	Primary     bool   `json:"primary" toml:"primary"`
	OldRevision string `json:"old_revision" toml:"old_revision"`
	NewRevision string `json:"new_revision" toml:"new_revision"`
}

type srcMaker func(r manifests.RemoteComponentConfig, dest string) (source.Source, error)

type SourceManager struct {
	components.ComponentReader
	maker          srcMaker
	sourceDir      string
	sourceSubDir   string
	remoteRegistry *repository.RemoteComponentRegistry
	sources        []sourcePlan
	lock           *lock.FileLock
}

func NewSourceManager(c *SourceManConfig) (*SourceManager, error) {
	registry, err := repository.NewRemoteComponentRegistry(c.RemoteDir)
	if err != nil {
		return nil, err
	}
	repo, err := repository.NewSourceComponentRepository(c.SourceDir, c.SourceSubDir, registry)
	if err != nil {
		return nil, fmt.Errorf("failed to create source component repo: %w", err)
	}
	srclock, err := lock.NewFileLock(filepath.Join(c.LockDir, "source-HASH.lock"), 90)
	if err != nil {
		return nil, err
	}
	return &SourceManager{
		ComponentReader: repo,
		sourceDir:       c.SourceDir,
		sourceSubDir:    c.SourceSubDir,
		remoteRegistry:  registry,
		maker:           DefaultSourceMaker,
		lock:            srclock,
	}, nil
}

func (s *SourceManager) sourceRoot(path string) string {
	return filepath.Join(s.sourceDir, s.sourceSubDir, path)
}

func (s *SourceManager) Sync(ctx context.Context, opts *source.SyncOpts) error {
	err := s.lock.LockOrWait(ctx)
	if err != nil {
		// TODO handle lock timeout differently?
		return err
	}
	defer func() {
		uerr := s.lock.Unlock()
		err = errors.Join(err, uerr)
	}()
	for i, src := range s.sources {
		o := &source.SyncOpts{}
		if src.Opts != nil {
			o = src.Opts
		} else if opts != nil {
			o = opts
		}
		report, err := src.Sync(ctx, *o)
		if err != nil {
			return fmt.Errorf("error syncing source: %w", err)
		}
		src.Report = report
		s.sources[i] = src
	}
	if err := s.Validate(); err != nil {
		return fmt.Errorf("sync resulted in invalid source cache: %w", err)
	}
	return nil
}

func (s *SourceManager) Report(ctx context.Context) map[string]source.SyncReport {
	result := make(map[string]source.SyncReport)
	for _, src := range s.sources {
		if src.Report != nil {
			result[src.key()] = *src.Report
		}
	}
	return result
}

func (s *SourceManager) Rollback(ctx context.Context, applied map[string]string) error {
	err := s.lock.LockOrWait(ctx)
	if err != nil {
		// TODO handle lock timeout differently?
		return err
	}
	defer func() {
		uerr := s.lock.Unlock()
		err = errors.Join(err, uerr)
	}()
	for _, src := range s.sources {
		if !src.Inspect().SupportsRollback {
			return fmt.Errorf("unsupported source type: %v", src.Source)
		}
	}
	before := make(map[string]string)
	for _, src := range s.sources {
		if src.Report == nil {
			return fmt.Errorf("no report for %v", src.Source)
		}
		before[src.key()] = src.Report.OldRevision
	}
	for i, src := range s.sources {
		if src.Primary {
			if err := s.rollbackSource(ctx, i, applied[src.key()], before[src.key()]); err != nil {
				return err
			}
		}
	}
	// the revision rolled back to can have other remotes than the one rolled back from
	reloaded, err := s.reloadRemotes(ctx)
	if err != nil {
		return fmt.Errorf("unable to load the remotes of the rolled back revision: %w", err)
	}
	for i := 0; i < len(s.sources); i++ {
		src := s.sources[i]
		if src.Primary {
			continue
		}
		old := before[src.key()]
		if applied[src.key()] == "" && old == "" {
			// reloaded remotes are the ones the rolled back revision has
			if reloaded {
				continue
			}
			// the remote was added by this sync
			if err := src.Clean(); err != nil {
				return err
			}
			continue
		}
		if err := s.rollbackSource(ctx, i, applied[src.key()], old); err != nil {
			return err
		}
	}
	return nil
}

// rollbackSource moves a source to its applied revision, or else to the one from before the sync
func (s *SourceManager) rollbackSource(ctx context.Context, i int, applied, old string) error {
	src := s.sources[i]
	current := src.Report.NewRevision
	target := cmp.Or(applied, old)
	if target == "" {
		return errors.New("primary source has no previous revision")
	}
	if target == current {
		if src.Primary {
			return errors.New("primary source previous revision is same as current")
		}
		return nil
	}

	log.Info("rolling back", "source", src.Source, "rollback_revision", target)
	report, err := s.syncRevision(ctx, src, target)
	if err != nil && old != "" && old != target && old != current {
		log.Warn("last applied revision is unavailable, using the one from before the sync", "source", src.Source, "rollback_revision", old, "error", err)
		report, err = s.syncRevision(ctx, src, old)
	}
	if err != nil {
		return fmt.Errorf("unable to rollback %v: %w", src.Source, err)
	}
	src.Report = report
	s.sources[i] = src
	return nil
}

// reloadRemotes reports whether there was a manifest to take the remotes from
func (s *SourceManager) reloadRemotes(ctx context.Context) (bool, error) {
	if _, err := os.Stat(s.sourceRoot(manifests.MateriaManifestFile)); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return true, s.loadRemotes(ctx, manifests.MateriaManifestFile)
}

func (s *SourceManager) syncRevision(ctx context.Context, src sourcePlan, revision string) (*source.SyncReport, error) {
	o := source.SyncOpts{Revision: revision}
	if src.Opts != nil {
		o.Subpath = src.Opts.Subpath
	}
	return src.Sync(ctx, o)
}

func (s *SourceManager) AddSource(newSource source.Source, opts *source.SyncOpts, report *source.SyncReport, primary bool) error {
	s.sources = append(s.sources, sourcePlan{Source: newSource, Primary: primary, Opts: opts, Report: report})
	return nil
}

func (s *SourceManager) LoadManifest(filename string) (*manifests.MateriaManifest, error) {
	man, err := manifests.LoadMateriaManifest(s.sourceRoot(filename))
	if err != nil {
		return nil, fmt.Errorf("error loading manifest: %w", err)
	}
	return man, nil
}

func (s *SourceManager) LoadRemotes(ctx context.Context, filename string) error {
	err := s.lock.LockOrWait(ctx)
	if err != nil {
		// TODO handle lock timeout differently?
		return err
	}
	defer func() {
		uerr := s.lock.Unlock()
		err = errors.Join(err, uerr)
	}()
	return s.loadRemotes(ctx, filename)
}

// loadRemotes expects the source lock to be held
func (s *SourceManager) loadRemotes(ctx context.Context, filename string) error {
	man, err := manifests.LoadMateriaManifest(s.sourceRoot(filename))
	if err != nil {
		return err
	}
	s.remoteRegistry.Reset()
	s.sources = slices.DeleteFunc(s.sources, func(p sourcePlan) bool { return !p.Primary })
	remoteKeys := slices.Sorted(maps.Keys(man.Remotes))
	for _, name := range remoteKeys {
		r := man.Remotes[name]
		if ok, _ := s.ComponentExists(name); ok {
			log.Debugf("loading remote component that's shadowed by a local component: %v", name)
		}
		localpath, err := s.remoteRegistry.ClonePath(name)
		if err != nil {
			return fmt.Errorf("invalid remote %v: %w", name, err)
		}
		remoteSource, err := s.maker(r, localpath)
		if err != nil {
			return fmt.Errorf("unable to construct remote %v: %w", name, err)
		}

		if r.Subpath != "" && !filepath.IsLocal(r.Subpath) {
			return fmt.Errorf("invalid subpath %q", r.Subpath)
		}
		// Do initial sync here since we need the repository manifest downloaded before loading the remotes
		// and will thus miss the initial Sync() call
		report, err := remoteSource.Sync(ctx, source.SyncOpts{
			Subpath:  r.Subpath,
			Revision: r.Revision,
		})
		if err != nil {
			return err
		}
		if err := s.remoteRegistry.Register(name, r.Subpath); err != nil {
			return err
		}
		if err := s.AddSource(remoteSource, &source.SyncOpts{
			Revision: r.Revision,
			Subpath:  r.Subpath,
		}, report, false); err != nil {
			return fmt.Errorf("unable to add remote component source %v: %w", name, err)
		}
		s.sources[len(s.sources)-1].Name = name
	}
	return s.remoteRegistry.Prune()
}

func (s *SourceManager) CleanAll(ctx context.Context) error {
	err := s.lock.LockOrWait(ctx)
	if err != nil {
		// TODO handle lock timeout differently?
		return err
	}
	defer func() {
		uerr := s.lock.Unlock()
		err = errors.Join(err, uerr)
	}()
	return s.Clean()
}

func DefaultSourceMaker(r manifests.RemoteComponentConfig, localpath string) (source.Source, error) {
	var remoteSource source.Source
	var err error

	if r.GitSource != nil {
		r.GitSource.LocalRepository = localpath
		remoteSource, err = git.NewGitSource(r.GitSource)
		if err != nil {
			return nil, fmt.Errorf("invalid git source: %w", err)
		}
	}
	if r.LocalSource != nil {
		r.LocalSource.Destination = localpath
		remoteSource, err = local.NewLocalFileSource(r.LocalSource)
		if err != nil {
			return nil, fmt.Errorf("invalid file source: %w", err)
		}
	}
	if r.OciSource != nil {
		r.OciSource.LocalRepository = localpath
		remoteSource, err = oci.NewOCISource(r.OciSource)
		if err != nil {
			return nil, fmt.Errorf("invalid oci source: %w", err)
		}
	}
	if remoteSource == nil {
		return nil, fmt.Errorf("no valid source config")
	}
	return remoteSource, nil
}
