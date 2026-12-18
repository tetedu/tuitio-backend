FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/tuitio-api ./cmd/api

# Optional target used by docker-compose.yml. It must stay ahead of the final
# stage, which is what a plain `docker build` (CI, Render) produces. Debian
# rather than Alpine, and a non-root user, because embedded Postgres refuses to
# run as root.
FROM build AS build-devstack
RUN CGO_ENABLED=0 go build -o /out/tuitio-devstack ./cmd/devstack

FROM debian:bookworm-slim AS devstack
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home app
USER app
WORKDIR /home/app
RUN mkdir .embedded-postgres-go
COPY --from=build-devstack /out/tuitio-devstack /usr/local/bin/tuitio-devstack
EXPOSE 8080
ENTRYPOINT ["tuitio-devstack"]

FROM alpine:3.20
RUN adduser -D app
USER app
COPY --from=build /out/tuitio-api /usr/local/bin/tuitio-api
EXPOSE 8080
ENTRYPOINT ["tuitio-api"]
