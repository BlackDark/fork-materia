# Changelog

Best effort list of major changes and bugfixes

## Deprecations

- The following server settings are deprecated:
    - `server.update_url`: replaced with `server.url`
    - `server.update_secret`: replaced with `Bearer token` auth with `server.token`
- The following facts are deprecated:
    - `hostname`: replaced with `host.hostname`
    - `interface`: replaced with `host.interfaces`
- The follow `[[Services]]` settings are deprecated:
  - `Static=true|false` -> use `Type = "unit"`
  - `Stopped=true|false` -> use `State = "lazy"` or `State = "inert"`. The former allows materia to still trigger the service. The latter blocks materia from touching it at all.

## Upcoming
- fix: `update` fails, and rolls back if enabled, when a service crashes shortly after it started. Services now have to stay up for `services.settle` seconds (default 30, `0` disables)
- fix: a rolled back revision is held back instead of being applied again on every run; `materia retry` forces it
- fix: a failed image pull leaves the whole component unchanged, and failing service actions are retried with a growing delay
- fix: containers using `.image`/`.build` units honour `services.timeout`, pods wait 10 minutes instead of 60000 seconds, and cleanups no longer move restarts ahead of the daemon-reload
- fix: `update` retries service actions that failed or never ran, one failed service no longer stops the others, and images are pulled before services are restarted
- feat: redacted source config now prints as part of `materia config`
- feat: fixed file based locking, enable file based locking by default, better lock config.
    - `lock.type` = `file|dbus|none`: lock type to use. If left blank, defaults to file
    - `lock.timeout`: setting to determine in seconds how long to wait when attempted to grab shared materia lock. Defaults to `0` (indefinitely).
    - `lock.lock_dir`: Where to store file based locks. Defaults to run directory (`/run/materia` for root, `/run/user/uid/materia` for rootless)
    - This is only relevant if you're running multiple materia/materia-related instances as the same user
    - `pkg/dirs` has been updated to return the `Run` directory, which is now consumed by socket pathing as well.
    - There is now an automatic file lock created for the `MATERIA_SOURCE_DIR`. This lock is created in `lock.lock_dir` and is otherwise non-user configurable
- feat: decouple source syncing from materia instance creation
- feat/chore: update built-in `age` dependency to support PQC
- feat: materia now attempts to recover from a full data directory (`/var/lib/materia`) deletion
- feat: `executor.provenance` config option (default true) to mark when resources are installed by materia outside of materia controlled directories
    - currently adds a drop-in when a systemd unit is installed to add metadata to the unit (what component installed it)
- feat: enable/disable actions also auto-reload, like systemctl enable/disable
- feat: server mode socket activation officially supported:
    - if server mode detects it's been started by a socket it disables the following settings:
        - `plan_interval`
        - `update_interval`
        - `facts_endpoint`
        - `update_endpoint`
        - `default` notification type
    - new `server.idle_timeout` config setting for amount of time (in seconds) to wait before stopping the server again
    - new `notify.info` notification target. Replaces `notify.default` for server announcements.
- feat: `config` facts namespace
    - `config.hostname`: the configured host name
    - `config.roles`: The configured roles
    - `materia.hostname` and `materia.roles` still exist and represent the actual hostname/roles list materia uses (i.e. the OS hostname unless another hostname is configured)
- rework: `server` mode no longer does a sync on start-up
- deprecated: removed `podman_command` setting and associated features
- docs: big cleanup
- chore: add `errortype` linting
- bugfix: improve dbus based locking
- bugfix: fix reading from source subpath failing if subpath isn't already created
- bugfix/rework: component overrides and extensions work as described
- bugfix: services no longer tracked only get removed if they're running

## [0.10.0-fork.4](https://github.com/BlackDark/fork-materia/compare/v0.10.0-fork.3...v0.10.0-fork.4) (2026-12-27)


### Bug Fixes

* **planner:** honour services.timeout for image, build and pod services ([cb5041a](https://github.com/BlackDark/fork-materia/commit/cb5041afd432787a5cd649690ad73a05214150f1)), refs [#22](https://github.com/BlackDark/fork-materia/issues/22)
* **plan:** run resource cleanups after service actions ([649ab22](https://github.com/BlackDark/fork-materia/commit/649ab2278246683a85d1dc479fad74ec0fee2d96)), refs [#22](https://github.com/BlackDark/fork-materia/issues/22)
* **rollback:** don't apply a rolled back revision again right away ([a295606](https://github.com/BlackDark/fork-materia/commit/a295606689072ab9c813dd9add7b606c7481052d)), refs [#21](https://github.com/BlackDark/fork-materia/issues/21) [#22](https://github.com/BlackDark/fork-materia/issues/22)
* **rollback:** keep a held revision through a passing error ([ccbbe1d](https://github.com/BlackDark/fork-materia/commit/ccbbe1da14d168bf5738276d5fe816f8ace91064))
* **rollback:** keep managing the host when the revision to stay on changed ([3fe66de](https://github.com/BlackDark/fork-materia/commit/3fe66de6b9d93f2aba879abe0e44a1932ba1347f))
* **rollback:** record and roll back only what a run has verified ([043b59b](https://github.com/BlackDark/fork-materia/commit/043b59bcc9ee59f4de6cc495445c2ef5bc8b752f))
* **rollback:** roll back a crash on the retry of an unapplied change ([cff9f9c](https://github.com/BlackDark/fork-materia/commit/cff9f9c69835639ebbe9d57355855c3c022663b5))
* **rollback:** roll back a failed final check even if the unit reads active ([3668a76](https://github.com/BlackDark/fork-materia/commit/3668a768e7febdfbc5d515be1cb9bf716f859b97))
* **update:** back off when retrying a service action that keeps failing ([61e52e0](https://github.com/BlackDark/fork-materia/commit/61e52e08d7e113b4c3a871b1c4a60566f1c62399)), refs [#22](https://github.com/BlackDark/fork-materia/issues/22)
* **update:** check the services before running cleanups ([ddc4c1a](https://github.com/BlackDark/fork-materia/commit/ddc4c1a0c5cb30e5f8c2456392f6c992af6f5586))
* **update:** end the backoff when a secret gets a new value ([7ccb568](https://github.com/BlackDark/fork-materia/commit/7ccb56863cc58d7f1ac83d888a4929412e2fbe64))
* **update:** fail services that crash right after they started ([5f0f6cd](https://github.com/BlackDark/fork-materia/commit/5f0f6cd70dce6c3210d070b1562eac4ba19d4d25)), refs [#20](https://github.com/BlackDark/fork-materia/issues/20)
* **update:** hold a component back when one of its images can't be pulled ([2fd64ad](https://github.com/BlackDark/fork-materia/commit/2fd64ad4630c7c7125e766c3ba6d6e21b99221a2)), refs [#22](https://github.com/BlackDark/fork-materia/issues/22)

## [0.10.0-fork.3](https://github.com/BlackDark/fork-materia/compare/v0.10.0-fork.2...v0.10.0-fork.3) (2026-12-27)


### Features

* add source file lock ([b61fe0e](https://github.com/BlackDark/fork-materia/commit/b61fe0e705ef99f326c1e31c77a1c8b7d63f0799))


### Bug Fixes

* **update:** retry service actions that failed or never ran ([#18](https://github.com/BlackDark/fork-materia/issues/18)) ([b8b2e26](https://github.com/BlackDark/fork-materia/commit/b8b2e26ef00009cf0a2dca5366b4c9ddb332dcc5))

## [0.10.0-fork.2](https://github.com/BlackDark/fork-materia/compare/v0.10.0-fork.1...v0.10.0-fork.2) (2026-12-21)


### Bug Fixes

* **validate:** load the manifest and check the components of the host ([#15](https://github.com/BlackDark/fork-materia/issues/15)) ([e02d84b](https://github.com/BlackDark/fork-materia/commit/e02d84b97c2cba5779baae788c38f779388009e5))

## [0.10.0-fork.1](https://github.com/BlackDark/fork-materia/compare/v0.9.0...v0.10.0-fork.1) (2026-12-21)


### Features

* **rollback:** roll back to the last applied revision ([#12](https://github.com/BlackDark/fork-materia/issues/12)) ([0477765](https://github.com/BlackDark/fork-materia/commit/047776555f47627e24b097dd25a550f6866d106e))
* **server:** report the progress of updates ([#10](https://github.com/BlackDark/fork-materia/issues/10)) ([105e397](https://github.com/BlackDark/fork-materia/commit/105e39748bcf698838b1e5241a61e9538e31859f))


### Bug Fixes

* **lock:** apply the lock settings and honor lock timeouts ([#7](https://github.com/BlackDark/fork-materia/issues/7)) ([0cc0bd5](https://github.com/BlackDark/fork-materia/commit/0cc0bd5701d28dbb70b877bc8afed8a5435a5601))
* **metrics:** report failed runs as failed ([#9](https://github.com/BlackDark/fork-materia/issues/9)) ([e835163](https://github.com/BlackDark/fork-materia/commit/e83516360c1d4d37ade130c3bcdec61b2fa21c04))
* **server:** sync the requested revision and load the manifest for facts ([#8](https://github.com/BlackDark/fork-materia/issues/8)) ([86d780f](https://github.com/BlackDark/fork-materia/commit/86d780fd09bccc831a072ab9ab03c3959e0d2efb))

## 0.8.3
- release: release source tarballs now include correct version information

## 0.8.2
- feat: create `metrics.prom` to output directory for `node_exporter` consumption
- feat: `source_subpath` setting for materia repositories in sub directories of the source repo.
    - i.e. Your materia repository no longer needs to be at the root of your Git or OCI source repository. All other ordering such as the MANIFEST.toml being at the root remains
- feat: Services config rework
- feat: `executor.verbose` to output each step as materia runs it
- feat: more runtime logging
- rework: actions no longer have components embeded in them
- deprecation: file source renamed to "local"
- bugfix: host `Overrides` no longer drop the component's `[Settings]` they don't set
- bugfix: non-existent services no longer fail triggers
- bugfix: fix static services stalling service check
- bugfix: actions correctly use the instanced component name everywhere
- bugfix: cleanup snippets a bit
- art: temporary logo design
- org: add atcr.io/primamateria.systems/materia image mirror

## 0.8.1
- feat: executor respects dynamic service timeouts when waiting for services to stabilize
    - This is to help cover situations where a service starts -> fails -> restarts via systemd -> stabilizes
- bugfix: Fix `materia.rootless` macro paths by passing executor config directly to macros.
    - this applies to all directory macros like `m_dataDir`, `m_outputDir`, etc.
- qol: `lastrun.toml` files in the previous saved plan format will be deleted upon facts collection instead of returning an error.
- feat: `server --show-config` prints out the server exclusive config options before starting the server
- feat: many server mode improvements
    - More logging at runtime
    - Server mode uses a fresh Materia instance for each plan/update/varlink_call so stale vault info isn't cached
    - cleaner varlink api

## 0.8.0
- feat: most materia packages are now public. This will be stabilized and documented better in 0.8 or 0.9.
    - This may also fix some bugs in server mode that (hopefully) no-one has noticed
- feat: git repos can reset on corrupted HEAD
- feat: git source supports `git.auth_token` for `Bearer: <token>` HTTP auth
- refactor: rewrote file management backend
    - Files are now installed with consistent permissions and using `os.Root` to prevent symlink/path escapping
    - You may notice an initial wave of `Update` actions as materia fixes installed file permissions. Note that changing permissions does count as a normal update action, so all triggered effects (container restarts,etc) will still occur
- feat/refactor: The `materia` container image is now built from `podman/stable` instead of `tumbleweed/bci:latest`
- ci: release tarballs and images are now signed via cosign. Public key for validation is in the repo and the main primamateria.systems website
- feat/rework: Redid `facts` generation. Facts are now denoted in dotted-path format.
    - Existing facts and their new versions:
        - `hostname` -> `materia.hostname`
        - `interface` -> `host.interfaces`
    - New facts
        - `host.hostname`: hostname as the OS sees its
        - `materia.roles`: Assigned roles
        - `materia.assigned_components`: Assigned components
        - `materia.installed_components`: Installed components
- feat: generate a $OUTPUTDIR/lastrun.toml file on `materia update` or `materia server update`. Up to five last-plan and last-run files are stored.
    - If you have existing `lastrun.toml` files, you need to remove them before running `materia facts`.
- feat: facts `materia` now shows last applied revision and timestamp and whether it was successful:
    - New facts:
        - `materia.last_revision`
        - `materia.last_run`
        - `materia.last_run_succesful`
- feat: server mode supports new `server.token` for `Bearer: token` style authentication:
    - example:
    ~~~ bash
    curl -v -X GET localhost:6284/facts \                                                                                                                                                                                                                                        12:17:19 AM
         -H "Authorization: Bearer secret" \
         -H "Accept: application/json"
    ~~~
    - this replaces the now deprecated `server.update_secret`.
- feat: other server config changes:
    - `server.url`: replaces `server.update_url`
    - `server.update_webhook` requires `server.update_secret` or `server.token`
    - `update_secret` or `token` checks are disabled by setting `server.url` to `localhost*`
- feat: new `/facts` endpoint for server mode. Enable with `server.facts_endpoint`  Requires `server.token` to be enabled.
- feat: new `/health` endpoint, automatically enabled when any other webhook is enabled or if `server.health` is `true`.
    - returns:
    ~~~json
        {
            "health":"ok",
            "timestamp":"current time"
        }
    ~~~
- bugfix: `lastplan`/`lastrun` files can no longer include un-redacted podman secrets. Thanks shirome on Matrix!
    - The planner no longer contains Podman secrets contents at all in the plan, even in memory, so this should not happen again
- feat: server and cli use same internal commands. Server now supports rollback
- chore: upgrade to Go 1.27.3
- feat/chore: rework `materia validate` to use new facts system


## 0.7.2
- bugfix: git sources now sync fully divergent branches correctly
- bugfix: git insecure/hostkeys has better handling
- docs: cleanup
- feat: `local` source replaces `file`.
- bugfix: standardize `resource-only` behaviour to always host-reload
- feat: enable shell completion
- feat: OCI sources now support rollback.
- chore: dependency bumps
- bugfix: X/Y Steps completed shows correct numbers on failure

## 0.7.1
- bugfix: services are only enabled/disabled when static
- bugfix: service coalescing no longer adds phantom action for enable/disable
- bugfix: bring back per action validation in planner
- chore: server,executor,planner,services,containers config smoothing
- bugfix: server config parsing
- feat: reorganize `install/` to have example configurations for each supported install method

## 0.7.0
- feat: Components with instanced systemd units (i.e. `unit@.service`) can now be instanced at the component level
- refactor: removed `autoUpdate` snippet, added `onBoot` and `harden` snippets.
- feat: Added `m_quadletDir`, `m_outputDir`, `m_scriptsDir`, `m_serviceDir` macros
- feat: simplified volume compression. `containers.compression_command` and `containers.compression_suffix` have been simplified into one `containers.compression` setting that can be blank, `gzip`, or `zstd`
- refactor/note: volume dump file are now in the format `volumename-volume.tar(.gz/zst)`.
- feat: `PreCommand` and `PostCommand` component manifest settings for running scripts before or after an update. Experimental.
- feat: Remote components can specify a `subpath` to use.
- tests: new testcontainers based setup to replace virter tests
- feat: `clean` command now attempts to gracefully remove components. Skippable with `--force`.
- feat: server mode can now listen on a webhook for sync/update requests.
    - `server.webhook` is now `server.notify_webhook`, though see also the new `notify` config block
    - `server.update_webhook` = true|false
    - `server.update_secret` = "shared secret"
    - `server.update_url` = URL to listen on. Default `:6284/webhook`
- feat: `lock` setting causes materia to create a dbus or file lock, preventing multiple instances from running destructive actions.
- feat: `materia server` now exposes a varlink api over its socket
- feat: `materia agent` now uses new varlink api
- refactor: materia now uses native podman bindings instead of wrapping the `podman` command. If you experience issues with this, use the `MATERIA_PODMAN_COMMAND` flag to restore the old behaviour.
- feat: quadlet drop-ins are now left-unchanged by `materia update`.
- feat: new service resource config setting: `Oneshot`.
- feat: experimental rollback on failure support. Enable with `rollback.kind = "service"`
    - service state health checks have been rewritten
    - Currently supports git source, OCI coming post 0.7.0
    - If a materia update leads to a failed service or a service is in the wrong state at the end of the update, checkout the last known git commit and run the update again
- feat: `notify` config block for configuring all webhook notifications in one place
    - Set `notify.triggers.update` to replace `server.notify_webhook`
    - Get notifications when rollback occurs with `notify.triggers.rollback`
    - `server.notify_webhook` is now deprecated and will be removed in a future release, server mode uses same notification code as everywhere else.
- refactor: removed `source.URL` guessing. `source.URL` is now passed directly to the sources config.

## 0.6.4
- No user facing changes

## 0.6.3
- bugfix: Remote components are downloaded correctly
- bugfix/refactor: Manifests are now loaded with `BurntSushi/toml` instead of koanf
- refactor: Updated containers are only automatically restarted when the container was running
- feat: better `podman exec` parsing
- bugfix: missing reload handler

## 0.6.2
- refactor: actions package is now public
- bugfix: better volume export error messages
- feat: add exec actions
- change: final service checks now only check for the services last state in the plan
- change: component actions are done in internal order again; i.e. all resource changes for a component will be done one after another
- change: the following config settings have been moved:
    - `secrets_prefix -> containers.secrets_prefix`
    - `timeout -> services.timeout`
    - `compression_cmd -> containers.compression_command`
    - `remote -> containers.remote`
- feat: new config settings:
    - `containers.compression_suffix`: what suffix to append to compressed volume dumps

## 0.6.1
- bugfix: use git.knownhosts

## 0.6.0
- refactor: planner,plan,containers,services, executor, and component loading modules have been publicized and refactored.
- feat: Component scripts are no longer a separate resource type. They are instead normal script resources that, when specified in the component manifest, are run in a transient systemd unit on installation/removal.
- bugfix: component removal ignores non-existent services
- bugfix/feat: `Overrides` now properly overrides manifests, new `Extensions` manifest option
- feat: add support for OCI images as repository sources.
- feat: experimental support for `.quadlets` files
- feat: LoadAllAttributes config setting for attributes engine to ignore host/role filtering
- feat: new `services` config block
- feat/refactor: remote components use new source format
- feat: `appMode` config option to generate `podman quadlet` compatible app files
#   ## Deprecations
- `cleanup`, `cleanup_volumes`, `backup_volumes`, `migrate_volumes` settings are now in the `planner` section.

## 0.5.1
- bugfix: fixed some typos around volume importing
- bugfix: safer component graph generation
- bugfix: safer services

## 0.5.0
- refactor: planner has been heavily refactored
- feat: Quadlet resources (.container,.pod,etc) can be used as services in Component services configurations
- feat: Containers that rely on Build or Image quadlets will use dynamic timeouts:
    - If the Build or Image quadlet has a services definition in the component manifest, materia will add that configured timeout to the default service timeout
    - Otherwise materia will use an extended timeout
- feat: New `planner` and `executor` config sections, deprecating the old `cleanup`,`cleanup_volumes`,`migrate_volumes`,`backup_volumes` config option locations
- feat: ensure volumes and networks exist when unit already started; this fixes situations like installing,removing, and reinstalling a volume. Since the volume service is still marked as `active` systemd wouldn't actually create a new volume.
- feat/bugfix: materia will no longer attempt to cleanup quadlets that are still in use by other containers

## 0.4.3
- bugfix: setting `attributes` config will force a default engine configuration
- bugfix: Materia will now only consider services in the `failed` state to be, well, failed.
- bugfix: Install build and image quadlets to the correct locations

## 0.4.2

- feat: restart containers and pods when resource updated by default
- Source types can now be specified with the `source.kind` option. The current `git://` or `file://` methods should work as before, see the `materia-source` reference page for details.
- bugfix: fix nosync function
- bugfix: use private key in .ssh when one isn't specified
- feat: support all unit types

## 0.4.1
- `materia` now does a dry-run of Quadlets update when running `systemctl daemon-reload` to prevent installing bad Quadlet files over working ones
- Support `.build` and `.image` quadlets
- bugfix: use triggered actions versus reload/restart map
- bugfix: correct when host reloads

## 0.4.0
- `autoUpdate` is now a macro as well as a snippet. The snippet will be deprecated Eventually (tm)
- Multiple Attributes engines can be configured; Materia will query all of them and merge the results in an unspecified order.
    - Related, the `attributes` configuration value now only forces the use of a specific engine and is no longer required.
- Materia manifests now support overriding component manifests for a given host
- `materia server` and `materia agent` now exist to provide a more classical GitOps experience
- Repository Manifests now support `Remote` components; components downloaded from a remote git repository or other location
- `Plan` now supports setting the output format. Adds support for JSON output.
- Env variable settings now correctly use `MATERIA_AGE__KEYFILE` format for attributes/source/other sub configs
- New `MIGRATE_VOLUMES` config option to enable volume migration on quadlet update: if a `.volume` quadlet is updated materia will:
    1. Stop services for the component
    2. Dump the existing volume to a tarball
    3. Delete the existing volume
    4. Restart the updated service to create the new volume
    5. Import the old volume tarball into the new volume

## 0.3.0
- Materia secrets are renamed as Component Attributes in order to better differentiate them from podman secrets.
- SOPS support as secrets backend
- Configuring attributes in repository manifests is removed, at least for now. The benefits of doing so were minimal and it greatly simplifies configuration.
- more flexible testing harness
- All manifest keys are now CamelCased to match systemd style. All config keys are now lowercase and snake_case to be more readable.
- Volume File Resources are removed (they never really worked)
- Resources now use their full relative filepaths as their names. If you have a resource in a folder e.g. `/var/lib/materia/source/components/hello/inner/foo.txt` it's name would be `inner/foo.txt` not `foo.txt`
- Resource clean-up supports custom network/pod/volume names

## 0.2.1
- fixed bug in configuration precedence rules: should now work as expected (i.e. CLI overrides Env overrides Config)

## 0.2.0
- Podman secrets integration in component manifests
- Resource cleanup upon quadlet removal

## 0.1.0
- Initial release
