FROM postgres:17-alpine

RUN apk add --no-cache aws-cli

COPY ops/backup.sh /usr/local/bin/tuitio-backup
COPY ops/restore.sh /usr/local/bin/tuitio-restore

USER postgres
ENTRYPOINT ["sh", "/usr/local/bin/tuitio-backup"]
