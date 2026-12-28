#!/bin/sh
set -eu

: "${BACKUP_FILE:?BACKUP_FILE is required}"
: "${RESTORE_DATABASE_URL:?RESTORE_DATABASE_URL is required}"

if [ ! -r "$BACKUP_FILE" ]; then
	printf 'Backup file is not readable: %s\n' "$BACKUP_FILE" >&2
	exit 1
fi

pg_restore --exit-on-error --no-owner --no-acl \
	--dbname="$RESTORE_DATABASE_URL" "$BACKUP_FILE"
