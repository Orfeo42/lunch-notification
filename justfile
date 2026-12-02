set shell := ["bash", "-euo", "pipefail", "-c"]

default:
    @just --list

gen-mocks dir="./...":
    go generate {{ dir }}

test dir="./...": gen-mocks
    go test -short {{ dir }}

auth credentials="credentials.json" token="token.json":
    GOOGLE_CREDENTIALS_FILE="{{ credentials }}" GOOGLE_TOKEN_FILE="{{ token }}" go run ./cmd/lunch-notification auth
    chmod 600 "{{ credentials }}" "{{ token }}"

run-once-cluster context="homelab":
    kubectl --context {{ context }} -n lunch-notification exec deploy/lunch-notification -- /lunch-notification run-once
