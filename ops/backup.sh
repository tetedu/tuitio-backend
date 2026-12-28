#!/bin/sh
set -eu

: "${DATABASE_URL:?DATABASE_URL is required}"
: "${S3_BUCKET:?S3_BUCKET is required}"
: "${AWS_ACCESS_KEY_ID:?AWS_ACCESS_KEY_ID is required}"
: "${AWS_SECRET_ACCESS_KEY:?AWS_SECRET_ACCESS_KEY is required}"
: "${AWS_DEFAULT_REGION:?AWS_DEFAULT_REGION is required}"

prefix=${S3_PREFIX:-tuitio/postgres}
timestamp=$(date -u '+%Y%m%dT%H%M%SZ')
object_key="${prefix%/}/tuitio-${timestamp}.dump"
dump_file=$(mktemp /tmp/tuitio-db-XXXXXX)
trap 'rm -f "$dump_file"' EXIT HUP INT TERM

pg_dump "$DATABASE_URL" --format=custom --no-owner --no-acl --file="$dump_file"
destination="s3://${S3_BUCKET}/${object_key}"
if [ -n "${S3_ENDPOINT:-}" ]; then
	aws s3 cp "$dump_file" "$destination" --endpoint-url "$S3_ENDPOINT" --only-show-errors
else
	aws s3 cp "$dump_file" "$destination" --only-show-errors
fi

printf 'Database backup uploaded: %s\n' "$destination"
