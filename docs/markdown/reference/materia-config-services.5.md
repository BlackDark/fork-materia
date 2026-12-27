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

#### `MATERIA_SERVICES__DRYRUN_QUADLETS`/**services.dryrun_quadlets**

Defaults to false.

Whether to run a dry-run of the quadlet generator before starting/stopping services.

Enable this if you need to make sure Quadlets are installed correctly before starting services.

#### `MATERIA_SERVICES__DBUS_SOCKET`/**services.dbus_socket**

If set, use this socket to connect to DBUS instead of the system defaults.
