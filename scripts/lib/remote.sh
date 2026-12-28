#!/usr/bin/env bash
# Shared helpers for deploy.sh and migrate.sh; sourced: the options both take, and the SSH connection to the target. The caller defines usage().

host="${HOST:-}"
ssh_user="${USER:-$(id -un)}"
dry_run="${DRY_RUN:-}"
ssh_opts="${SSH_OPTS:-}"

# usage_error reports a wrong command line and exits 2.
usage_error() {
    echo "$1" >&2
    usage >&2
    exit 2
}

# common_option reads the option at the start of its arguments and sets
# common_args to the number of arguments it took. It returns 1 for an option
# that is not shared.
# shellcheck disable=SC2034  # common_args and dry_run are read by the scripts that source this file
common_option() {
    case "$1" in
        --host) host="$2"; common_args=2 ;;
        --user) ssh_user="$2"; common_args=2 ;;
        --dry-run) dry_run=1; common_args=1 ;;
        -h|--help) usage; exit 0 ;;
        *) return 1 ;;
    esac
}

# set_target derives the SSH destination and arguments from the options.
set_target() {
    [[ -n "$host" ]] || usage_error "--host is required"
    target="$ssh_user@$host"
    # shellcheck disable=SC2206  # word splitting of SSH_OPTS is the point
    ssh_args=($ssh_opts)
}

say()  { printf '\n== %s\n' "$*"; }
step() { printf '  %s\n' "$*"; }

# run_remote runs a command string on the target. The strings are built by the
# caller and expand on this side before being sent. That is intended: every
# value interpolated into one is a path or flag the calling script owns, except
# the temporary directory name, which the target's mktemp printed.
# shellcheck disable=SC2029
run_remote() { ssh "${ssh_args[@]}" "$target" "$@"; }
