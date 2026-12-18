#!/bin/sh
# Run a command with the variables from .env, if that file exists. Variables
# already set in the environment win, so `DATABASE_URL=... make migrate` never
# touches the database named in .env. Values are taken literally, not evaluated.
set -eu

if [ -f .env ]; then
	while IFS= read -r line || [ -n "$line" ]; do
		case "$line" in
		'' | \#*) continue ;;
		[A-Za-z_]*=*) ;;
		*) continue ;;
		esac
		key=${line%%=*}
		value=${line#*=}
		case "$key" in *[!A-Za-z0-9_]*) continue ;; esac
		case "$value" in
		\"*\") value=${value#\"} value=${value%\"} ;;
		\'*\') value=${value#\'} value=${value%\'} ;;
		esac
		if ! printenv "$key" >/dev/null; then
			export "$key=$value"
		fi
	done <.env
fi

exec "$@"
