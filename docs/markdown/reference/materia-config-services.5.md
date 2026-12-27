---
title: MATERIA-CONFIG-SERVICES
section: 5
header: User Manual
footer: materia 0.8.0
date: October 2026
author: stryan
---

## Name
materia-config-services - Materia services configuration settings

## Synopsis

`/etc/materia/config.toml`, `$MATERIA_SERVICES__<option-name>`

## Description

Adjust how Materia interacts with systemd.

## Options

Presented in `environmental variable`/**TOML config line option** format.

#### `MATERIA_SERVICES__TIMEOUT`/**services.timeout**

Defaults to `90`.

How long, in seconds, to wait when starting/stopping systemd services when no service resource timeout is configured.

Some services wait longer than this: pods wait at least 600 seconds, and a container whose `Image=` is a `.image` or `.build` quadlet waits at least as long as that resource's manifest `Timeout`.

#### `MATERIA_SERVICES__SETTLE`/**services.settle**

Defaults to `30`. `0` turns the check off.

How long, in seconds, a started or restarted service has to stay up. After the last service action **materia** waits this long once, for all of them together, and then fails every service that systemd restarted in the meantime or that is no longer active. A failed service is rolled back if rollback is enabled, and otherwise retried by the next run. Oneshot services (the manifest's `Oneshot` setting or a `Type=oneshot` unit) are not checked, and neither are reloads.

If **materia** is stopped before the window closes, the next run checks the service again without restarting it, unless it has crashed since. A single automatic restart within the window counts as a failure, even if the service then stays up. A service that only comes up within `rollback.grace_period` is checked from the moment it recovered.

#### `MATERIA_SERVICES__DRYRUN_QUADLETS`/**services.dryrun_quadlets**

Defaults to false.

Whether to run a dry-run of the quadlet generator before starting/stopping services.

Enable this if you need to make sure Quadlets are installed correctly before starting services.

#### `MATERIA_SERVICES__DBUS_SOCKET`/**services.dbus_socket**

If set, use this socket to connect to DBUS instead of the system defaults.
