#!/bin/sh
set -eu
case "${TOPIC_SEMANTICS_ENABLED:-false}" in
  true|TRUE|True|1|t|T) ;;
  *) echo 'Semantic definition bootstrap disabled'; exit 0 ;;
esac
exec psql -X --set ON_ERROR_STOP=1 --file /bootstrap/definitions.sql
