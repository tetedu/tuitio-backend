#!/bin/sh
set -eu

image=${BACKUP_IMAGE:-tuitio-backup}
prefix=${S3_PREFIX:-tuitio/postgres}
prefix=${prefix%/}
: "${DATABASE_URL:?DATABASE_URL is required}"
: "${RESTORE_DATABASE_URL:?RESTORE_DATABASE_URL is required}"
: "${S3_BUCKET:?S3_BUCKET is required}"
: "${S3_ENDPOINT:?S3_ENDPOINT is required}"
: "${AWS_ACCESS_KEY_ID:?AWS_ACCESS_KEY_ID is required}"
: "${AWS_SECRET_ACCESS_KEY:?AWS_SECRET_ACCESS_KEY is required}"
: "${AWS_DEFAULT_REGION:?AWS_DEFAULT_REGION is required}"

workdir=$(mktemp -d)
trap 'rm -rf "$workdir"' EXIT HUP INT TERM

aws() {
	docker run --rm --network host \
		-e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_DEFAULT_REGION \
		--entrypoint aws "$image" "$@"
}

psql() {
	docker run --rm --network host --entrypoint psql "$image" "$@"
}

attempt=0
until psql "$DATABASE_URL" -At -c 'SELECT 1' >/dev/null 2>&1; do
	attempt=$((attempt + 1))
	if [ "$attempt" -ge 30 ]; then
		printf 'PostgreSQL test service did not become ready\n' >&2
		exit 1
	fi
	sleep 2
done

attempt=0
until aws s3api list-buckets --endpoint-url "$S3_ENDPOINT" >/dev/null 2>&1; do
	attempt=$((attempt + 1))
	if [ "$attempt" -ge 30 ]; then
		printf 'S3-compatible test service did not become ready\n' >&2
		exit 1
	fi
	sleep 2
done

aws s3 mb "s3://${S3_BUCKET}" --endpoint-url "$S3_ENDPOINT"
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -c \
	"CREATE TABLE IF NOT EXISTS backup_roundtrip (id INT PRIMARY KEY, value TEXT); TRUNCATE backup_roundtrip; INSERT INTO backup_roundtrip VALUES (1, 'roundtrip-ok');"

docker run --rm --network host \
	-e DATABASE_URL -e S3_BUCKET -e S3_PREFIX \
	-e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_DEFAULT_REGION -e S3_ENDPOINT \
	"$image"

key=$(aws s3api list-objects-v2 --bucket "$S3_BUCKET" --prefix "$prefix/" \
	--endpoint-url "$S3_ENDPOINT" --query 'Contents[0].Key' --output text)
if [ "$key" = "None" ] || [ -z "$key" ]; then
	printf 'Backup object was not uploaded\n' >&2
	exit 1
fi
docker run --rm --network host -v "$workdir:/backup" \
	-e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_DEFAULT_REGION \
	--user "$(id -u):$(id -g)" -e HOME=/tmp \
	--entrypoint aws "$image" s3 cp "s3://${S3_BUCKET}/${key}" /backup/restore.dump \
	--endpoint-url "$S3_ENDPOINT" --only-show-errors

psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -c "CREATE DATABASE backup_restore_test;"
docker run --rm --network host -v "$workdir:/backup" \
	--user "$(id -u):$(id -g)" \
	-e BACKUP_FILE=/backup/restore.dump -e RESTORE_DATABASE_URL \
	--entrypoint sh "$image" /usr/local/bin/tuitio-restore

actual=$(psql "$RESTORE_DATABASE_URL" -At -v ON_ERROR_STOP=1 \
	-c "SELECT value FROM backup_roundtrip WHERE id = 1;")
if [ "$actual" != "roundtrip-ok" ]; then
	printf 'Restored database value = %s, want roundtrip-ok\n' "$actual" >&2
	exit 1
fi
printf 'Backup/restore round-trip succeeded\n'
