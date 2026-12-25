# PostgreSQL backups and restore

The [`db-backup` workflow](../.github/workflows/db-backup.yml) runs daily at
03:17 UTC and can also be started with **Run workflow**. It uses `pg_dump`
custom-format archives and uploads them to S3-compatible object storage,
avoiding Render's paid cron service.

Configure these GitHub repository secrets:

- `BACKUP_DATABASE_URL`: the externally reachable PostgreSQL URL (for Render,
  use its external connection string, not the private internal URL).
- `BACKUP_S3_ACCESS_KEY_ID` and `BACKUP_S3_SECRET_ACCESS_KEY`: credentials
  scoped to the backup bucket.

Configure these repository variables:

- `BACKUP_S3_BUCKET`: the bucket name.
- `BACKUP_S3_ENDPOINT`: the S3-compatible endpoint URL; leave empty for AWS S3.
- `BACKUP_S3_REGION`: region, default `us-east-1`.
- `BACKUP_S3_PREFIX`: object prefix, default `tuitio/postgres`.

The included [lifecycle policy](../ops/s3-lifecycle.json) expires the default
prefix after 30 days. Apply it once to a dedicated backup bucket (change the
prefix in the policy if `BACKUP_S3_PREFIX` differs):

```bash
aws s3api put-bucket-lifecycle-configuration \
  --bucket "$BACKUP_S3_BUCKET" \
  --lifecycle-configuration file://ops/s3-lifecycle.json
```

To restore, download an archive to a clean, empty database and run the
version-matched restore image. Do not point this at a live database: restore
into a separate database first, verify the application, then update
`DATABASE_URL` during a planned cutover.

```bash
docker build -f ops/backup.Dockerfile -t tuitio-backup .
aws s3 cp "s3://$BACKUP_S3_BUCKET/tuitio/postgres/<backup>.dump" /tmp/tuitio.dump
docker run --rm -v /tmp:/backup \
  -e BACKUP_FILE=/backup/tuitio.dump \
  -e RESTORE_DATABASE_URL="$RESTORE_DATABASE_URL" \
  --entrypoint sh tuitio-backup /usr/local/bin/tuitio-restore
```

The [`backup-restore-test` workflow](../.github/workflows/backup-restore-test.yml)
exercises a real Postgres dump, upload to a local S3-compatible service,
download, and restore on every pull request and push to `main`.
