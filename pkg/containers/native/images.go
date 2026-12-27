package native

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"charm.land/log/v2"
	"go.podman.io/podman/v6/pkg/bindings/images"
	"primamateria.systems/materia/pkg/containers"
)

func (n *NativeManager) GetImage(_ context.Context, nameOrId string) (*containers.Image, error) {
	img, err := images.GetImage(n.conn, nameOrId, nil)
	if err != nil {
		return nil, err
	}
	return &containers.Image{
		Names: img.RepoTags,
		ID:    img.ID,
	}, nil
}

func (n *NativeManager) ListImages(ctx context.Context) ([]*containers.Image, error) {
	imageList, err := images.List(n.conn, nil)
	if err != nil {
		return nil, err
	}
	result := make([]*containers.Image, 0, len(imageList))
	for _, i := range imageList {
		result = append(result, &containers.Image{
			Names: i.RepoTags,
			ID:    i.ID,
		})
	}
	return result, nil
}

func (n *NativeManager) RemoveImage(_ context.Context, nameOrId string) error {
	_, err := images.Remove(n.conn, []string{nameOrId}, &images.RemoveOptions{})
	return errors.Join(err...)
}

// a hung registry must not keep the materia lock forever
const pullTimeout = 30 * time.Minute

func (n *NativeManager) PullImage(ctx context.Context, pull containers.ImagePull) error {
	opts := new(images.PullOptions).WithPolicy(pull.Policy).WithQuiet(true)
	if pull.AuthFile != "" {
		// the client reads the file, so a containerized materia may not see the host path
		if _, err := os.Stat(pull.AuthFile); err != nil {
			log.Warn("can't read authfile, leaving the pull to systemd", "image", pull.Image, "authfile", pull.AuthFile, "error", err)
			return nil
		}
		opts.WithAuthfile(pull.AuthFile)
	}
	if pull.SkipTLSVerify {
		opts.WithSkipTLSVerify(true)
	}
	// the bindings take the connection from the context, so derive from it rather than from ctx
	pctx, cancel := context.WithTimeout(n.conn, pullTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	if _, err := images.Pull(pctx, pull.Image, opts); err != nil {
		return fmt.Errorf("unable to pull %v: %w", pull.Image, err)
	}
	return nil
}
