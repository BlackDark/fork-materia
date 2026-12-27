---
title: MATERIA-CONFIG
section: 5
header: User Manual
footer: materia 0.8.3
date: December 2026
author: stryan
---

## Name
materia-config - Materia configuration settings

## Synopsis

`/etc/materia/config.toml`, `$MATERIA_<option-name>`

## Description

Materia is designed to be entirely configured via environmental variables (`MATERIA_*`). However for administrative convenience it is possible to also configure it via a TOML config file.

Materia will automatically attempt to use the config file located at `/etc/materia/config.toml`. Alternatively, `-c` can be used to specify the file.

When both environmental variables and a config file are used, config file settings are overwritten by environmental variables.

Materia will by default use any and all configured attributes engines.

For configuring repository sources, see `materia-source(5)`

For configuring extra planner features (Podman resource cleanup, volume data migration, etc) see `materia-config-planner(5)`.

For configuring extra execution features (Remove invalid components on failed execution, etc) see `materia-config-executor(5)`.

For configuring server mode features, see `materia-config-server(5)`.

For configuring attributes management with `age`, see `materia-config-age(5)`.

For configuring attributes management with `sops`, see `materia-config-sops(5)`.

For other config sections, see the `See Also` section


## Options
Presented in *environmental variable*/**TOML config line option** format.

#### `MATERIA_ATTRIBUTES`/**attributes**

Attributes Engine config to use. Optional, if not configured Materia will use all attributes engines configured.

If set, Materia will ignore all configured attributes engines besides the one specified.

Ensures there is a default configuration for the engine.

#### `MATERIA_HOSTNAME`/**hostname**

Hostname to use for fact generation and component assignment. If not specified, defaults to system hostname

#### `MATERIA_DEBUG`/**debug**

Enable extra debug logging. Default false

#### `MATERIA_USE_STDOUT`/**use_stdout**

Log to `STDOUT` instead of `STDERR`

#### `MATERIA_ROLES`/**roles**

Use these assigned roles instead of what's in the `materia-manifest(5)`

#### `MATERIA_NOSYNC`/**nosync**

Do not sync source repository before running operations.

#### `MATERIA_SOURCE_SUBPATH`/**source_subpath**

Look for the materia repository in this subpath of the configured source repository

#### `MATERIA_MATERIA_DIR`/**materia_dir**

Root directory for materia directories. Defaults to `/var/lib/materia` for root and `XDG_DATA_HOME/materia` for nonroot.

#### `MATERIA_SOURCE_DIR`/**source_dir**

Directory where materia keeps local cache of source repository. Defaults to `MATERIA_DIR/source`

#### `MATERIA_OUTPUT_DIR`/**output_dir**

Directory where materia outputs `lastrun`,`lastplan`, and other output state files. Defaults to `MATERIA_DIR/output`

#### `MATERIA_QUADLET_DIR`/**quadlet_dir**

Directory where materia installs quadlet files. Defaults to `/etc/containers/systemd` for root and `XDG_CONFIG_HOME/containers/systemd` for nonroot.

#### `MATERIA_SERVICE_DIR`/**service_dir**

Directory where materia installs non-generated systemd unit files. Defaults to `/etc/systemd/system` for root and `XDG_CONFIG_HOME/systemd/user` for nonroot.

#### `MATERIA_SCRIPTS_DIR`/**scripts_dir**

Directory where materia installs scripts resources. Defaults to `/usr/local/bin/` for root and `$HOME/.local/bin` for nonroot.

#### `MATERIA_REMOTE_DIR`/**remote_dir**

Directory where materia keeps local cache of remote components. Defaults to `MATERIA_DIR/remote`

#### `MATERIA_RUN_DIR`/**run_dir**

Directory where materia stores run-time related files, like locks and sockets. Defaults to `/run/materia/` for root and `XDG_RUNTIME_DIR/materia` for nonroot.

#### `MATERIA_ROOTLESS`/**rootless**

(EXPERIMENTAL)

Enables `rootless` mode for Materia in a container. Causes materia to parse its own container's bind mounts to determine where on the host machine directories are. Use when you're running materia in a rootless container and are bind-mounting the user directories to the normal materia root directories in the container i.e. `-v /home/user/.config/containers/systemd:/etc/containers/systemd`.

#### `MATERIA_APPMODE`/**appmode**

Generate `.app` files when installing quadlets to keep them compatible with Podman 5 `podman quadlet commands`.

Soft-Deprecated: Podman 6 no longer uses `.app` files so this feature will not be updated

#### `MATERIA_LOCK__TYPE`/**lock.type**

The type of lock Materia uses to prevent multiple Materia-related processes from interfering with each other.

Valid options are `file`,`dbus`, or `none`. Dbus based locking may require a dbus policy to be installed.

Defaults to `file` (located at `/run/materia/lockfile`)

#### `MATERIA_LOCK__TIMEOUT`/**lock.timeout**

How long in seconds to wait when attempting to acquire the materia lock. Defaults to `0` (indefinitely).

#### `MATERIA_LOCK__LOCK_DIR`/**lock.lock_dir**

Alternate location to store lock files instead of the `MATERIA_RUN_DIR` directory.

#### `MATERIA_ROLLBACK__KIND`/**rollback.kind**

(EXPERIMENTAL)

Enables `rollback` mode for the `update` command. When this is enabled, Materia will detect failures during an update and, if possible, rollback to a previous state of the source repository and re-run the update with whatever rollback method that repository source supports.

This feature currently works with the `git` and `oci` sources. When rolling back, Materia will checkout whatever commit the local repository cache was on before the most recent sync.

The setting value will determine what health check system to use. Currently the only supported option is "service": Materia will rollback if a service state change causes the service to enter the `failed` state or if the final service check reports a different state than expected. A failed image pull does not trigger a rollback: the service keeps running its old container and is retried by the next `update`.

Materia rolls back to the source revisions that were last applied, as recorded in the output directory. If there are none, it uses the revisions from before the current sync. There is no rollback if the current revision was already applied successfully.

A revision counts as applied when everything the run changed worked, even if other components were held back, waiting, or failing without having been changed. A run that changed nothing only counts if nothing is left to do. For the same reason there is no rollback for a failure in a component the run did not change, unless the run changed nothing at all and the service had not failed before, or the files of that service are not part of an applied revision yet.

An `update` that was rolled back exits with a non-zero exit code.

The rolled back revision is recorded in `MATERIA_OUTPUT_DIR`/`held-revision.toml`. While the source still points at it, **materia** stays on the revision it rolled back to: files that drifted are still corrected and pending service actions are still retried, and an `update` exits with 0 and logs a warning with the held revision and the next retry. The held revision is tried again after 1 hour, then after a wait that doubles up to 24 hours, so that a passing cause does not need a new commit. A new revision ends the hold at once, and so does `materia retry`. If **materia** cannot get back to the revision it wants to stay on, the run fails and the next one tries again. After 3 failures spread over at least 15 minutes it logs an error and applies the current revision. `materia validate` always looks at the newest revision.

Valid options: "service".

#### `MATERIA_ROLLBACK__GRACE_PERIOD`/**rollback.grace_period**

How long in seconds to wait for a failed service to recover before it counts as unhealthy. Only applies to services that systemd restarts automatically (`Restart=` is set to anything but `no`). Defaults to `0` (don't wait). A service that does come up still has to stay up for `services.settle` seconds afterwards.

## See Also

`materia-config-age(5)`, `materia-config-containers(5)`, `materia-config-executor(5)`, `materia-config-file(5)`, `materia-config-notify(5)`, `materia-config-planner(5)`, `materia-config-server(5)`, `materia-config-services(5)`, `materia-config-sops(5)`, `materia-manifest(5)`, `materia-source(5)`.
