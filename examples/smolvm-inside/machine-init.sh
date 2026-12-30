#!/bin/sh
exec unshare --pid --fork --mount-proc /lib/systemd/systemd
