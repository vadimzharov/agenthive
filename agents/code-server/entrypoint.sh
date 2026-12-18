#!/bin/sh
ulimit -c 0
exec /sbin/tini -- code-server "$@"
