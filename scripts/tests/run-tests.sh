#!/usr/bin/env bash
# Usage: run-tests.sh [test-name-substring] -- tests backup.sh, restore.sh and verify-stack.sh against stub Docker and curl commands in $TMPDIR.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPTS_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

BACKUP="$SCRIPTS_DIR/backup.sh"
RESTORE="$SCRIPTS_DIR/restore.sh"
VERIFY_STACK="$SCRIPTS_DIR/verify-stack.sh"
LINT_PIPES="$SCRIPTS_DIR/lint-early-exit-pipes.sh"
FAKE_DOCKER="$SCRIPT_DIR/fake-docker"

PASS=0
FAIL=0
FAILED_TESTS=()

# --- assertions -----------------------------------------------------------

fail() {
    printf '    FAIL: %s\n' "$*" >&2
    return 1
}

assert_ok() {
    local desc="$1"
    shift
    "$@" >/dev/null 2>&1 || fail "$desc: expected success, got exit $?"
}

# expect_failure runs a command that must fail, capturing output in $OUT; returns non-zero if it succeeded.
OUT=""
expect_failure() {
    local desc="$1"
    shift
    if OUT="$("$@" 2>&1)"; then
        fail "$desc: expected failure, but the command succeeded"
        return 1
    fi
    return 0
}

assert_eq() {
    [ "$2" = "$3" ] || fail "$1: expected '$3', got '$2'"
}

# assert_contains refuses an empty needle. Every string contains the empty
# string, so such a call can never fail, and five of them sat in this file
# since the initial import asserting a safety property that was never checked.
# No caller can legitimately want one: an exact match is assert_eq, and
# an absence is its own assertion with its own positive control.
assert_contains() {
    if [ -z "$3" ]; then
        fail "$1: assert_contains was given an empty needle, which every string contains, so the assertion could never fail. Use assert_eq for an exact match, or an absence assertion with a positive control."
        return 1
    fi
    case "$2" in
    *"$3"*) : ;;
    *) fail "$1: output did not contain '$3'
--- output ---
$2
--------------" ;;
    esac
}

assert_file() {
    [ -f "$2" ] || fail "$1: expected file to exist: $2"
}

assert_no_file() {
    [ ! -e "$2" ] || fail "$1: expected path NOT to exist: $2"
}

# Archive assertions capture tar output first, avoiding SIGPIPE under pipefail.

# assert_archive_has_member LABEL ARCHIVE MEMBER: the listing names MEMBER.
assert_archive_has_member() {
    local listing
    listing="$(tar -tzf "$2")" || fail "$1: cannot list $2" || return 1
    case "$listing" in
    *"$3"*) : ;;
    *) fail "$1: $2 has no member $3" ;;
    esac
}

# assert_archive_member_holds LABEL ARCHIVE MEMBER TEXT: MEMBER contains TEXT.
assert_archive_member_holds() {
    local content
    content="$(tar -xzOf "$2" "$3")" || fail "$1: cannot extract $3 from $2" || return 1
    assert_contains "$1" "$content" "$4"
}

# Stack-untouched assertions: the action log is unchanged by the operation, and the stub log proves the stub ran.

stack_actions() {
    [ -s "$FAKE_DOCKER_ROOT/log" ] || {
        fail "the fake docker stub was never invoked ($FAKE_DOCKER_ROOT/log is absent or empty), so its action log proves nothing"
        return 1
    }
    cat "$FAKE_DOCKER_ROOT/actions" 2>/dev/null
    return 0
}

# assert_stack_untouched_since fails if the stack was stopped, started or
# brought up after $2 was captured with stack_actions.
assert_stack_untouched_since() {
    local desc="$1" before="$2" after
    after="$(stack_actions)" || return 1
    [ "$after" = "$before" ] || fail "$desc: the refused operation acted on the stack
--- action log before ---
$before
--- action log after ---
$after
--------------------------"
}

# assert_stack_never_touched is the same property for a test whose operation
# under test is the first thing to run: the action log must still be empty,
# and the docker log must not be.
assert_stack_never_touched() {
    local desc="$1" actions
    actions="$(stack_actions)" || return 1
    [ -z "$actions" ] || fail "$desc: expected the stack to be untouched, but the action log holds:
$actions"
}


# --- fixture --------------------------------------------------------------

# new_fixture builds a throwaway repository and fake Docker state, and exports
# the environment the scripts read. Every test gets a fresh one.
new_fixture() {
    TEST_TMP="$(mktemp -d)"
    export FAKE_DOCKER_ROOT="$TEST_TMP/docker"
    export NETMON_REPO_ROOT="$TEST_TMP/repo"
    export NETMON_COMPOSE_FILE="$TEST_TMP/repo/docker-compose.yml"
    export NETMON_PROJECT="go-netmon"
    export DOCKER="$FAKE_DOCKER"
    # Unroutable port: the logical export fails instantly rather than waiting
    # on a timeout, which also exercises the "web UI unavailable" path.
    export NETMON_WEBUI_URL="http://127.0.0.1:1"
    export NETMON_HELPER_IMAGE="alpine:3.19"

    mkdir -p "$NETMON_REPO_ROOT"
    printf 'global:\n  default_poll_interval: 30\n' >"$NETMON_REPO_ROOT/config.yaml"
    printf 'global:\n  scrape_interval: 30s\n' >"$NETMON_REPO_ROOT/prometheus.yml"
    printf 'services: {}\n' >"$NETMON_COMPOSE_FILE"

    # The MIB source tree: a host directory, not a volume, bind-mounted into
    # two services. Nested, with a dotfile, so "replaced entirely" is something
    # the round trip can actually prove.
    MIB_TREE="$NETMON_REPO_ROOT/mibs"
    mkdir -p "$MIB_TREE/standard" "$MIB_TREE/cisco"
    printf 'IF-MIB DEFINITIONS ::= BEGIN\n' >"$MIB_TREE/standard/IF-MIB.txt"
    printf 'INET-ADDRESS-MIB DEFINITIONS ::= BEGIN\n' >"$MIB_TREE/standard/INET-ADDRESS-MIB.txt"
    printf 'CISCO-BGP4-MIB DEFINITIONS ::= BEGIN\n' >"$MIB_TREE/cisco/CISCO-BGP4-MIB.my"
    printf 'MIB sources\n' >"$MIB_TREE/README.md"
    printf 'imported\n' >"$MIB_TREE/.import-marker"

    mkdir -p "$FAKE_DOCKER_ROOT"
    printf '%s\n' webui-data go-netmon-data prometheus-data grafana-data \
        >"$FAKE_DOCKER_ROOT/compose-volumes"
    write_services_json "$MIB_TREE"
    printf '%s\n' go-netmon webui prometheus grafana >"$FAKE_DOCKER_ROOT/running"
    # The images this daemon HAS. "docker image inspect" reports a name that is
    # not here as missing, exactly as a real daemon does -- which is what makes
    # ImageID's empty-id branch reachable at all. The list matches
    # the images in every service rendering the suite writes.
    printf '%s\n' go-netmon:latest go-netmon-webui:latest \
        prom/prometheus:latest grafana/grafana:latest \
        >"$FAKE_DOCKER_ROOT/images"
    # Fake containers as "<id> <project> <config_files>"; the baseline is all owned by this compose file.
    printf '%s go-netmon %s\n' ours1 "$NETMON_COMPOSE_FILE" \
        >"$FAKE_DOCKER_ROOT/containers"

    local v
    for v in webui-data go-netmon-data prometheus-data grafana-data; do
        mkdir -p "$FAKE_DOCKER_ROOT/volumes/go-netmon_$v/data"
        printf 'go-netmon' >"$FAKE_DOCKER_ROOT/volumes/go-netmon_$v/project"
    done

    # Recognisable contents so a round trip can be checked by value, not just
    # by "the command exited zero".
    printf 'devices=4 profiles=1 mibs=170\n' \
        >"$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"
    mkdir -p "$FAKE_DOCKER_ROOT/volumes/go-netmon_go-netmon-data/data/uploaded"
    printf 'IF-MIB source\n' \
        >"$FAKE_DOCKER_ROOT/volumes/go-netmon_go-netmon-data/data/uploaded/IF-MIB.txt"
    printf 'tsdb head\n' \
        >"$FAKE_DOCKER_ROOT/volumes/go-netmon_prometheus-data/data/wal"
    printf 'grafana.db\n' \
        >"$FAKE_DOCKER_ROOT/volumes/go-netmon_grafana-data/data/grafana.db"

    # An unlabelled look-alike, mirroring the stray volume on the real host.
    # No test may ever cause this to be read or written.
    mkdir -p "$FAKE_DOCKER_ROOT/volumes/go-netmon-data/data"
    printf 'DO NOT TOUCH\n' >"$FAKE_DOCKER_ROOT/volumes/go-netmon-data/data/stray"
}

# write_services_json renders docker compose config JSON with the MIB tree at /app/mibs; with no argument, no MIB mount.
write_services_json() {
    local mib="${1:-}" mount=""
    [ -n "$mib" ] && mount="$(printf '"volumes":[{"type":"bind","source":"%s","target":"/app/mibs","read_only":true}],' "$mib")"
    cat >"$FAKE_DOCKER_ROOT/services.json" <<EOF
{"services":{"go-netmon":{${mount}"image":"go-netmon:latest"},
             "webui":{${mount}"image":"go-netmon-webui:latest"},
             "prometheus":{"image":"prom/prometheus:latest"},
             "grafana":{"image":"grafana/grafana:latest"}}}
EOF
}

# tree_fingerprint hashes a host directory's relative paths and contents, so
# "the tree came back exactly" is a checked fact.
tree_fingerprint() {
    (cd "$1" 2>/dev/null &&
        find . \( -type f -o -type d \) -print0 | sort -z |
        xargs -0 -I{} sh -c 'printf "%s " "{}"; [ -f "{}" ] && sha256sum <"{}" || echo dir' |
        sha256sum) || printf 'absent'
}

drop_fixture() {
    [ -n "${TEST_TMP:-}" ] && rm -rf "$TEST_TMP"
    TEST_TMP=""
}

# volume_fingerprint hashes a fake volume's contents so "unchanged" is a
# checked fact rather than an assumption.
volume_fingerprint() {
    (cd "$FAKE_DOCKER_ROOT/volumes/$1/data" 2>/dev/null &&
        find . -type f -print0 | sort -z | xargs -0 sha256sum 2>/dev/null | sha256sum) || printf 'absent'
}

make_backup() {
    "$BACKUP" --name "$1" "${@:2}" >/dev/null 2>&1
}

# use_fake_curl puts a curl stub first on PATH, for one test. It answers a URL
# from the file "$FAKE_CURL_ROOT/<url path>.json" with status 200, or the one
# "answer" was given. A path with no file answers 500. Like curl, it fails on an
# HTTP error only with -f, and prints the status for -w '\n%{http_code}'.
use_fake_curl() {
    export FAKE_CURL_ROOT="$TEST_TMP/curl"
    mkdir -p "$TEST_TMP/bin" "$FAKE_CURL_ROOT"
    cat >"$TEST_TMP/bin/curl" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
path="" fail_on_error=0 write_out=""
while [ $# -gt 0 ]; do
    case "$1" in
    http://*) path="${1#http://*/}" ;;
    -w)
        [ "$2" = '\n%{http_code}' ] || {
            printf 'fake curl: unknown -w format: %s\n' "$2" >&2
            exit 2
        }
        write_out=1
        shift
        ;;
    --*) ;;
    -*f*) fail_on_error=1 ;;
    esac
    shift
done
[ -n "$path" ] || {
    printf 'fake curl: no URL given\n' >&2
    exit 2
}
printf '%s\n' "$path" >>"$FAKE_CURL_ROOT/log"
file="$FAKE_CURL_ROOT/$path.json" status=500
[ -f "$file" ] && status="$(cat "$file.status")"
rc=0
if [ "$status" -ge 400 ] && [ "$fail_on_error" -eq 1 ]; then
    printf 'curl: (22) The requested URL returned error: %s\n' "$status" >&2
    rc=22
elif [ -f "$file" ]; then
    cat "$file"
fi
[ -z "$write_out" ] || printf '\n%s' "$status"
exit "$rc"
EOF
    chmod +x "$TEST_TMP/bin/curl"
    export PATH="$TEST_TMP/bin:$PATH"
}

# answer URL_PATH BODY [STATUS] sets what the curl stub returns for one path.
answer() {
    local file="${FAKE_CURL_ROOT:?}/$1.json"
    mkdir -p "$(dirname "$file")"
    printf '%s' "$2" >"$file"
    printf '%s' "${3:-200}" >"$file.status"
}

# serve_stack makes the curl stub answer as a stack with one device, one
# profile and one directly assigned MIB.
serve_stack() {
    use_fake_curl
    export NETMON_PROM_URL="http://127.0.0.1:2"
    answer api/devices '{"devices":[{"id":1,"name":"r1","address":"192.0.2.1","snmp_version":"2c","port":161,"effective_poll_interval":30}]}'
    answer api/profiles '{"profiles":[{"id":5,"name":"core"}]}'
    answer api/mibs '{"mibs":[{"id":7,"name":"IF-MIB"}]}'
    answer api/poller/config '{}'
    answer api/devices/1/mibs '{"all_mibs":[{"id":7}],"direct_mibs":[{"id":7}]}'
    answer api/devices/1/profiles '{"profiles":[{"name":"core"}]}'
    answer api/devices/1/mibs/7/assignment '{"enabled":true}'
    answer api/profiles/5/mibs '{"mibs":[{"id":7}]}'
    answer api/profiles/5/mibs/7/assignment '{"enabled":true}'
    answer api/v1/label/__name__/values '{"data":["up"]}'
    answer api/v1/status/tsdb '{"data":{"headStats":{"numSeries":1}}}'
    answer api/v1/query_range '{"data":{"result":[{"values":[[1700000000,"1"]]}]}}'
    answer api/v1/query '{"data":{"result":[{"value":[1700000000,"10"]}]}}'
}

# write_capture FILE CAPTURED_AT_UNIX OLDEST_UNIX writes a stack capture.
write_capture() {
    jq -n --argjson at "$2" --argjson oldest "$3" \
        '{captured_at: ($at | todate),
          config: {devices: [], profiles: [], mib_count: 0, mib_names: [], device_state: []},
          metrics: {distinct_metric_names: 1, head_series: 1,
                    oldest_up_sample_unix: $oldest, up_samples_in_window: 1}}' >"$1"
}

# --- tests: verify-stack --------------------------------------------------

test_verify_stack_capture_matches_itself() {
    serve_stack
    local out
    out="$("$VERIFY_STACK" capture "$TEST_TMP/a.json" 2>&1)" || fail "capture failed: $out" || return 1
    assert_eq "assignment captured" \
        "$(jq -c '.config.device_state[0]' "$TEST_TMP/a.json")" \
        '{"name":"r1","address":"192.0.2.1","poll_interval":30,"all_mib_ids":[7],"direct_mib_ids":[7],"profiles":["core"],"direct_assignments":[{"mib_id":7,"assignment":{"enabled":true}}]}' || return 1
    out="$("$VERIFY_STACK" compare "$TEST_TMP/a.json" "$TEST_TMP/a.json" 2>&1)" ||
        fail "a capture did not match itself: $out"
}

test_verify_stack_failed_capture_keeps_the_existing_file() {
    serve_stack
    rm -- "${FAKE_CURL_ROOT:?}/api/v1/label/__name__/values.json"
    printf 'earlier capture\n' >"$TEST_TMP/before.json"
    expect_failure "capture without Prometheus" "$VERIFY_STACK" capture "$TEST_TMP/before.json" || return 1
    assert_contains "reason" "$OUT" "cannot reach Prometheus" || return 1
    assert_eq "earlier capture kept" "$(cat "$TEST_TMP/before.json")" "earlier capture" || return 1

    expect_failure "capture to a new file" "$VERIFY_STACK" capture "$TEST_TMP/new/after.json" || return 1
    assert_eq "no partial file left" "$(find "$TEST_TMP/new" -type f; find "$TEST_TMP" -maxdepth 1 -name 'before.json?*')" ""
}

test_verify_stack_compare_rejects_an_incomplete_capture() {
    local bad="$TEST_TMP/bad.json" good="$TEST_TMP/good.json" body
    write_capture "$good" 1700000000 1699990000
    assert_ok "control: a complete capture" "$VERIFY_STACK" compare "$good" "$good" || return 1
    for body in '' '{}' '{"config":{}}' '{"metrics":{}}' 'not json'; do
        printf '%s' "$body" >"$bad"
        expect_failure "both captures hold '$body'" "$VERIFY_STACK" compare "$bad" "$bad" || return 1
        assert_contains "reason" "$OUT" "not a complete capture" || return 1
        expect_failure "the later capture holds '$body'" "$VERIFY_STACK" compare "$good" "$bad" || return 1
        assert_contains "reason" "$OUT" "not a complete capture" || return 1
    done
}

test_verify_stack_capture_fails_when_a_device_request_fails() {
    local path
    for path in api/devices/1/mibs api/devices/1/profiles api/devices/1/mibs/7/assignment; do
        serve_stack
        rm -- "${FAKE_CURL_ROOT:?}/${path:?}.json"
        expect_failure "capture without $path" "$VERIFY_STACK" capture "$TEST_TMP/a.json" || return 1
        assert_contains "reason" "$OUT" "of device 1" || return 1
        assert_no_file "no capture written" "$TEST_TMP/a.json" || return 1
    done
}

test_verify_stack_compare_allows_for_the_moving_window() {
    local window=$((30 * 86400)) at=1700000000 out
    local later=$((at + 7200))
    write_capture "$TEST_TMP/before.json" "$at" "$((at - window))"
    write_capture "$TEST_TMP/after.json" "$later" "$((later - window))"
    out="$("$VERIFY_STACK" compare "$TEST_TMP/before.json" "$TEST_TMP/after.json" 2>&1)" ||
        fail "history that fills the window was reported lost: $out" || return 1
    assert_contains "verdict" "$out" "PRESERVED" || return 1

    # History that starts inside both windows gets no allowance for the elapsed time.
    write_capture "$TEST_TMP/before.json" "$at" "$((at - 86400))"
    write_capture "$TEST_TMP/after.json" "$later" "$((at - 86400 + 7200))"
    expect_failure "lost history" "$VERIFY_STACK" compare "$TEST_TMP/before.json" "$TEST_TMP/after.json" || return 1
    assert_contains "verdict" "$OUT" "LOST" || return 1

    # The window recorded in the capture decides, not the one set at compare time.
    write_capture "$TEST_TMP/before.json" "$at" "$((at - 86400))"
    write_capture "$TEST_TMP/after.json" "$later" "$((later - 86400))"
    jq --argjson w "$((later - 86400))" '.metrics.window_start_unix = $w' "$TEST_TMP/after.json" >"$TEST_TMP/after1d.json"
    out="$("$VERIFY_STACK" compare "$TEST_TMP/before.json" "$TEST_TMP/after1d.json" 2>&1)" ||
        fail "the recorded window was not used: $out"
}

test_verify_stack_capture_records_its_window_start() {
    serve_stack
    local out
    out="$(NETMON_HISTORY_LOOKBACK_DAYS=2 "$VERIFY_STACK" capture "$TEST_TMP/a.json" 2>&1)" || fail "capture failed: $out" || return 1
    assert_eq "window start is 2 days before the capture" \
        "$(jq '(.captured_at | fromdate) - .metrics.window_start_unix | . >= 172800 and . < 172860' "$TEST_TMP/a.json")" "true"
}

# --- tests: backup --------------------------------------------------------

test_backup_exports_logical_records() {
    serve_stack
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"
    assert_eq "logical" "$(jq -c .logical "$dir/manifest.json")" \
        '{"status":"ok","counts":{"devices":1,"profiles":1,"mibs":1}}' || return 1
    assert_eq "device assignments" "$(jq -c '.[0].direct_assignments' "$dir/logical/device-mibs.json")" \
        '[{"mib_id":7,"assignment":{"enabled":true}}]' || return 1
    assert_eq "profile assignments" "$(jq -c '.[0].assignments' "$dir/logical/profile-mibs.json")" \
        '[{"mib_id":7,"assignment":{"enabled":true}}]'
}

test_backup_completes_when_the_web_ui_answer_is_unusable() {
    serve_stack
    local n=0 path body dir
    for path in api/devices api/profiles api/mibs api/poller/config; do
        for body in '' '[]' 'not json'; do
            [ "$path$body" = 'api/poller/config[]' ] && continue
            n=$((n + 1))
            serve_stack
            answer "$path" "$body"
            make_backup "b$n" || fail "backup stopped when $path answered '$body'" || return 1
            dir="$NETMON_REPO_ROOT/backups/b$n"
            assert_eq "logical when $path answered '$body'" "$(jq -c .logical "$dir/manifest.json")" \
                '{"status":"unavailable","counts":{}}' || return 1
            assert_file "checksums" "$dir/checksums.sha256" || return 1
        done
    done
}

test_backup_logical_export_fails_when_a_record_cannot_be_read() {
    local n=0 path status dir
    for path in api/devices/1/mibs/7/assignment api/profiles/5/mibs/7/assignment api/devices/1/profiles; do
        for status in 500 200; do
            n=$((n + 1))
            serve_stack
            answer "$path" '' "$status"
            make_backup "b$n" || fail "backup stopped when $path answered $status without a body" || return 1
            dir="$NETMON_REPO_ROOT/backups/b$n"
            assert_eq "logical when $path answered $status without a body" \
                "$(jq -c .logical "$dir/manifest.json")" '{"status":"unavailable","counts":{}}' || return 1
            assert_file "checksums" "$dir/checksums.sha256" || return 1
        done
    done
}

test_backup_records_a_missing_assignment_as_null() {
    serve_stack
    answer api/devices/1/mibs/7/assignment 'storage: MIB 7 is not assigned to device 1' 404
    answer api/profiles/5/mibs/7/assignment 'storage: MIB 7 is not assigned to profile 5' 404
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"
    assert_eq "logical status" "$(jq -r .logical.status "$dir/manifest.json")" "ok" || return 1
    assert_eq "device assignments" "$(jq -c '.[0].direct_assignments' "$dir/logical/device-mibs.json")" \
        '[{"mib_id":7,"assignment":null}]' || return 1
    assert_eq "profile assignments" "$(jq -c '.[0].assignments' "$dir/logical/profile-mibs.json")" \
        '[{"mib_id":7,"assignment":null}]'
}

test_backup_creates_verifiable_archive() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"

    assert_file "manifest" "$dir/manifest.json" || return 1
    assert_file "checksums" "$dir/checksums.sha256" || return 1

    local v
    for v in webui poller metrics grafana; do
        assert_file "member $v" "$dir/volumes/$v.tar.gz" || return 1
    done
    assert_file "config.yaml" "$dir/config/config.yaml" || return 1
    assert_file "compose reference" "$dir/config/reference/docker-compose.yml" || return 1

    assert_eq "schema" "$(jq -r .schema_version "$dir/manifest.json")" "2" || return 1
    assert_eq "consistency" "$(jq -r .consistency "$dir/manifest.json")" "cold-offline" || return 1
    assert_eq "project" "$(jq -r .compose.project "$dir/manifest.json")" "go-netmon" || return 1
    assert_eq "volume count" "$(jq '.volumes | length' "$dir/manifest.json")" "4" || return 1
    assert_eq "components" "$(jq -r '.components | join(",")' "$dir/manifest.json")" \
        "config,mibs,webui,poller,metrics,grafana" || return 1
    assert_eq "images recorded" "$(jq '.images | length' "$dir/manifest.json")" "4" || return 1

    # The web UI is deliberately unreachable in the fixture; the manifest must
    # say so rather than implying a logical export happened.
    assert_eq "logical status" "$(jq -r .logical.status "$dir/manifest.json")" "unavailable" || return 1

    (cd "$dir" && sha256sum --quiet -c checksums.sha256) ||
        fail "checksums.sha256 does not verify" || return 1
}

test_backup_restarts_the_stack_afterwards() {
    make_backup b1 || fail "backup failed" || return 1
    assert_eq "running services restored" \
        "$(sort "$FAKE_DOCKER_ROOT/running" | tr '\n' ' ')" "go-netmon grafana prometheus webui " || return 1
    assert_contains "stopped then started" "$(cat "$FAKE_DOCKER_ROOT/actions")" "stopped"
}

test_backup_keep_stopped_leaves_stack_down() {
    make_backup b1 --keep-stopped || fail "backup failed" || return 1
    assert_eq "stack left stopped" "$(tr -d '\n' <"$FAKE_DOCKER_ROOT/running")" "" || return 1
}

# fail_compression STATUS makes every "gzip -6" fail, so an archive cannot be written.
fail_compression() {
    local real
    real="$(command -v gzip)"
    mkdir -p "$FAKE_DOCKER_ROOT/bin"
    # shellcheck disable=SC2016  # expanded by the written script
    printf '#!/bin/sh\n[ "$1" = -6 ] && exit %s\nexec %s "$@"\n' "$1" "$real" >"$FAKE_DOCKER_ROOT/bin/gzip"
    chmod +x "$FAKE_DOCKER_ROOT/bin/gzip"
}

test_backup_fails_when_services_stay_down() {
    local dir="$NETMON_REPO_ROOT/backups/b1" first down status=0 out
    first="$(head -n 1 "$FAKE_DOCKER_ROOT/running")"
    down="$(tail -n +2 "$FAKE_DOCKER_ROOT/running" | tr '\n' ' ')"
    printf '1\n' >"$FAKE_DOCKER_ROOT/start-status"
    out="$("$BACKUP" --name b1 2>&1)" || status=$?
    assert_eq "exit status" "$status" "3" || return 1
    assert_eq "one service came back" "$(cat "$FAKE_DOCKER_ROOT/running")" "$first" || return 1
    assert_contains "says the backup is complete and where" "$out" "the backup is complete: $dir" || return 1
    assert_contains "names the services that are down" "$out" "services not running: ${down% }" || return 1
    assert_file "manifest" "$dir/manifest.json" || return 1
    (cd "$dir" && sha256sum --quiet -c checksums.sha256) || fail "checksums.sha256 does not verify"
}

test_backup_failure_keeps_its_status_when_services_stay_down() {
    local status=0 out
    fail_compression 7
    printf '1\n' >"$FAKE_DOCKER_ROOT/start-status"
    out="$(PATH="$FAKE_DOCKER_ROOT/bin:$PATH" "$BACKUP" --name b1 2>&1)" || status=$?
    assert_eq "exit status" "$status" "7" || return 1
    assert_contains "warns about the services" "$out" "could not start services again" || return 1
    case "$out" in *"backup is complete"*) fail "a failed backup is called complete" ;; esac
}

test_backup_succeeds_when_no_restart_is_due() {
    printf '1\n' >"$FAKE_DOCKER_ROOT/start-status"
    make_backup b1 --keep-stopped || fail "backup with --keep-stopped failed" || return 1
    # The stack is down now.
    make_backup b2 || fail "backup of a stopped stack failed"
}

# set_mixed_states leaves one service running, one restarting and one paused.
set_mixed_states() {
    printf 'go-netmon\n' >"$FAKE_DOCKER_ROOT/running"
    printf 'webui\n' >"$FAKE_DOCKER_ROOT/restarting"
    printf 'prometheus\n' >"$FAKE_DOCKER_ROOT/paused"
}

# last_action_before PATTERN prints the last compose stop or start, with its
# services, that the stub logged before the first line that holds PATTERN.
last_action_before() {
    awk -v pattern="$1" 'index($0, pattern) {exit} / (stop|start) / {last = $0}
        END {sub(/.* (stop|start) /, last ~ / stop / ? "stop " : "start ", last); print last}' \
        "$FAKE_DOCKER_ROOT/log"
}

test_backup_stops_restarting_and_paused_services() {
    local out
    set_mixed_states
    out="$("$BACKUP" --name b1 2>&1)" || fail "backup failed: $out" || return 1
    assert_eq "stopped before the first copy" "$(last_action_before 'tar -C /src')" \
        "stop go-netmon webui prometheus" || return 1
    assert_eq "running afterwards" \
        "$(sort "$FAKE_DOCKER_ROOT/running" | tr '\n' ' ')" "go-netmon prometheus webui " || return 1
    assert_eq "none paused afterwards" "$(cat "$FAKE_DOCKER_ROOT/paused")" "" || return 1
    assert_eq "warnings that name the restarting service, and only that one" \
        "$(grep -c 'already restarting before the backup: webui$' <<<"$out")" "1"
}

test_backup_does_not_warn_when_no_service_was_restarting() {
    local out
    out="$("$BACKUP" --name b1 2>&1)" || fail "backup failed: $out" || return 1
    case "$out" in *"already restarting"*) fail "warns about a restarting service: $out" ;; esac
}

# assert_backup_ends_when_listing_fails N makes the Nth service listing fail.
assert_backup_ends_when_listing_fails() {
    printf '%s\n' "$1" >"$FAKE_DOCKER_ROOT/ps-fail-at"
    expect_failure "backup with an unknown set of services" "$BACKUP" --name b1 || return 1
    assert_eq "the listing failed" "$([ -e "$FAKE_DOCKER_ROOT/ps-fail-at" ] || echo yes)" "yes" || return 1
    assert_contains "says why" "$OUT" "could not list the running services" || return 1
    assert_stack_never_touched "failed listing" || return 1
    assert_eq "no copy" "$(grep -c 'tar -C /src' "$FAKE_DOCKER_ROOT/log")" "0" || return 1
    assert_no_file "backup directory" "$NETMON_REPO_ROOT/backups/b1"
}

test_backup_ends_when_services_cannot_be_listed() {
    assert_backup_ends_when_listing_fails 1
}

test_backup_ends_when_restarting_services_cannot_be_listed() {
    assert_backup_ends_when_listing_fails 2
}

test_backup_names_a_restarting_service_as_down() {
    local status=0 out
    printf '1\n' >"$FAKE_DOCKER_ROOT/start-status"
    printf 'webui\n' >"$FAKE_DOCKER_ROOT/start-restarting"
    out="$("$BACKUP" --name b1 2>&1)" || status=$?
    assert_eq "exit status" "$status" "3" || return 1
    assert_eq "webui is restarting" "$(cat "$FAKE_DOCKER_ROOT/restarting")" "webui" || return 1
    assert_contains "names it as down" "$out" "services not running: webui prometheus grafana"
}

# The listings are: active services, restarting services, then the check.
test_backup_says_when_the_state_after_a_failed_restart_is_unknown() {
    local status=0 out
    printf '1\n' >"$FAKE_DOCKER_ROOT/start-status"
    printf '3\n' >"$FAKE_DOCKER_ROOT/ps-fail-at"
    out="$("$BACKUP" --name b1 2>&1)" || status=$?
    assert_eq "exit status" "$status" "3" || return 1
    assert_eq "the listing failed" "$([ -e "$FAKE_DOCKER_ROOT/ps-fail-at" ] || echo yes)" "yes" || return 1
    assert_contains "says the backup is complete" "$out" "the backup is complete: " || return 1
    assert_contains "says that the state is unknown" "$out" "their state could not be checked" || return 1
    case "$out" in *"services not running:"*) fail "lists services without knowing their state: $out" ;; esac
}

test_backup_never_touches_unlabelled_lookalike() {
    local before after
    before="$(volume_fingerprint go-netmon-data)"
    make_backup b1 || fail "backup failed" || return 1
    after="$(volume_fingerprint go-netmon-data)"
    assert_eq "stray volume untouched" "$after" "$before" || return 1
    # Members are named by component, so no archive member can be confused with
    # the stray volume, and the manifest names only project-labelled volumes.
    assert_file "poller member named by component" \
        "$NETMON_REPO_ROOT/backups/b1/volumes/poller.tar.gz" || return 1
    assert_eq "manifest lists only project volumes" \
        "$(jq -r '[.volumes[].docker_volume] | sort | join(",")' \
            "$NETMON_REPO_ROOT/backups/b1/manifest.json")" \
        "go-netmon_go-netmon-data,go-netmon_grafana-data,go-netmon_prometheus-data,go-netmon_webui-data"
}

test_backup_rejects_unlabelled_target_volume() {
    : >"$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/project"
    expect_failure "unlabelled volume" "$BACKUP" --name b1 || return 1
    assert_contains "refusal message" "$OUT" "refusing to touch it" || return 1
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1"
}

# A project container created from a different compose file, described by its labels.
test_backup_rejects_foreign_containers_in_project() {
    # Exited, so the ownership query needs ps -a to see it.
    printf '%s go-netmon %s exited\n' theirs1 /elsewhere/docker-compose.yml \
        >>"$FAKE_DOCKER_ROOT/containers"
    expect_failure "foreign containers" "$BACKUP" --name b1 || return 1
    assert_contains "refusal message" "$OUT" "does not own" || return 1
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1"
}

# The fake docker's refusals of unasked questions are asserted, along with the valid shapes.
test_fake_docker_refuses_queries_it_does_not_understand() {
    local root out failed=0
    root="$(mktemp -d)"
    printf 'c1 go-netmon /x/docker-compose.yml\n' >"$root/containers"

    _fake_ps() { FAKE_DOCKER_ROOT="$root" "$FAKE_DOCKER" ps "$@" 2>&1; }

    # Shapes docker really honours must work, including the -f alias.
    local shape
    for shape in "--filter" "-f"; do
        if ! out="$(_fake_ps -aq "$shape" 'label=com.docker.compose.project=go-netmon')" \
            || [ "$out" != "c1" ]; then
            fail "the fake rejected a valid '$shape' query: $out" || failed=1
        fi
    done

    # Malformed filters each paired with a valid project filter, so only filter validation can refuse.
    local bad
    for bad in 'label=com.docker.compose.project.config_files!=/x.yml' \
               'label=com.docker.compose.project_name=go-netmon'; do
        for shape in "--filter" "-f"; do
            if out="$(_fake_ps -aq --filter 'label=com.docker.compose.project=go-netmon' "$shape" "$bad")"; then
                fail "the fake accepted a malformed filter via $shape alongside a valid one: $bad" || failed=1
            fi
        done
    done

    if out="$(_fake_ps -aq --no-trunc --filter 'label=com.docker.compose.project=go-netmon')"; then
        fail "the fake accepted an argument it does not model: --no-trunc" || failed=1
    fi
    if out="$(_fake_ps -aq)"; then
        fail "the fake answered a match-all listing" || failed=1
    fi

    # Two project filters is a conflict, not an override: docker would apply
    # both and match neither, so an answer decided by argument order is a
    # dropped filter wearing different clothes.
    if out="$(_fake_ps -aq --filter 'label=com.docker.compose.project=other' \
                            --filter 'label=com.docker.compose.project=go-netmon')"; then
        fail "the fake accepted two conflicting project filters: $out" || failed=1
    fi

    # State. Without -a, docker shows only running containers, so the stub must
    # too -- otherwise an ownership query that lost its -a still sees stopped
    # foreign containers here and passes, while production goes blind to them.
    printf 'c2 go-netmon /x/docker-compose.yml exited\n' >>"$root/containers"
    out="$(_fake_ps -aq --filter 'label=com.docker.compose.project=go-netmon')"
    case "$out" in
        *c2*) ;;
        *) fail "the fake hid a stopped container from 'ps -aq': $out" || failed=1 ;;
    esac
    # The command must succeed, list the running container and omit the stopped one.
    if ! out="$(_fake_ps -q --filter 'label=com.docker.compose.project=go-netmon')"; then
        fail "the fake rejected a valid 'ps -q' query: $out" || failed=1
    else
        case "$out" in
            *c1*) ;;
            *) fail "'ps -q' listed no running container, so its output proves nothing: $out" || failed=1 ;;
        esac
        case "$out" in
            *c2*) fail "the fake showed a stopped container to 'ps -q', which real docker does not" || failed=1 ;;
        esac
    fi

    # The inspect template is compared exactly, not by substring.
    if out="$(FAKE_DOCKER_ROOT="$root" "$FAKE_DOCKER" inspect \
        --format '{{index .Config.Labels "com.docker.compose.project.config_files_TYPO"}}' c1 2>&1)"; then
        fail "the fake answered a template it does not model: $out" || failed=1
    fi
    if ! out="$(FAKE_DOCKER_ROOT="$root" "$FAKE_DOCKER" inspect \
        --format '{{index .Config.Labels "com.docker.compose.project.config_files"}}' c1 2>&1)"; then
        fail "the fake rejected the template production actually uses: $out" || failed=1
    elif [ "$out" != "/x/docker-compose.yml" ]; then
        fail "the fake returned the wrong field for the config_files template: $out" || failed=1
    fi

    unset -f _fake_ps
    rm -rf "$root"
    [ "$failed" -eq 0 ]
}


# Fail closed when docker inspect fails for a container docker ps listed.
test_backup_refuses_when_a_container_cannot_be_inspected() {
    printf '%s go-netmon %s exited\n' theirs1 /elsewhere/docker-compose.yml \
        >>"$FAKE_DOCKER_ROOT/containers"
    printf '1\n' >"$FAKE_DOCKER_ROOT/inspect-status"

    expect_failure "uninspectable container" "$BACKUP" --name b1 || { rm -f "$FAKE_DOCKER_ROOT/inspect-status"; return 1; }
    rm -f "$FAKE_DOCKER_ROOT/inspect-status"

    # Pin the inspect-only inner message and require the ps message absent.
    assert_contains "refusal names the cause" "$OUT" "could not establish ownership" || return 1
    assert_contains "the INSPECT branch is what refused" "$OUT" \
        "could not read the compose file behind container" || return 1
    case "$OUT" in
        *"could not list the containers in project"*)
            fail "the ps path refused, so this test did not exercise inspect" || return 1 ;;
    esac

    # And nothing was produced. A refusal that still wrote an archive would be
    # a refusal in the message only.
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1"
}

# A failed docker query must not read as "nothing foreign".
test_backup_refuses_when_ownership_cannot_be_established() {
    printf '1\n' >"$FAKE_DOCKER_ROOT/ps-status"
    expect_failure "unanswerable ownership query" "$BACKUP" --name b1 || return 1
    rm -f "$FAKE_DOCKER_ROOT/ps-status"
    assert_contains "refusal names the cause" "$OUT" "could not establish ownership" || return 1
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1"
}

test_backup_rejects_unknown_component() {
    expect_failure "unknown component" "$BACKUP" --name b1 --only webui,bogus || return 1
    assert_contains "names the bad component" "$OUT" "unknown component 'bogus'" || return 1
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1"
}

test_backup_rejects_existing_destination() {
    make_backup b1 || fail "first backup failed" || return 1
    expect_failure "existing destination" "$BACKUP" --name b1 || return 1
    assert_contains "refusal message" "$OUT" "already exists"
}

test_backup_only_selects_requested_components() {
    make_backup b1 --only metrics || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"
    assert_eq "one volume" "$(jq '.volumes | length' "$dir/manifest.json")" "1" || return 1
    assert_eq "component" "$(jq -r '.volumes[0].component' "$dir/manifest.json")" "metrics" || return 1
    # config is not selected, so its files are captured for reference but
    # flagged as not restorable.
    assert_eq "config not restorable" \
        "$(jq -r '[.config_files[].restorable] | unique | join(",")' "$dir/manifest.json")" "false"
}

# --- tests: verification --------------------------------------------------

test_verify_accepts_a_good_backup() {
    make_backup b1 || fail "backup failed" || return 1
    local out
    out="$("$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --verify-only 2>&1)" ||
        fail "verification of a good backup failed" || return 1
    assert_contains "reports success" "$out" "backup verified" || return 1
    assert_contains "says nothing changed" "$out" "nothing was changed"
}

# fixture_state prints the mode, type and path of every file the fixture holds,
# with its checksum, except the stub's own log.
fixture_state() {
    (cd "$TEST_TMP" && find . -path ./docker/log -prune -o -printf '%m %y %l %p\n' | sort &&
        find . -path ./docker/log -prune -o -type f -print0 | sort -z | xargs -0 sha256sum)
}

test_verify_only_changes_nothing() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" before after
    chmod 640 "$dir/manifest.json"
    chmod 700 "$MIB_TREE/cisco"

    before="$(fixture_state)"
    assert_contains "control: the state names the manifest" "$before" "640 f  ./repo/backups/b1/manifest.json" || return 1
    assert_ok "good archive" "$RESTORE" --from "$dir" --verify-only || return 1
    after="$(fixture_state)"
    assert_eq "state after a good archive" "$after" "$before" || return 1

    printf 'x' >>"$dir/volumes/webui.tar.gz"
    before="$(fixture_state)"
    expect_failure "corrupted archive" "$RESTORE" --from "$dir" --verify-only || return 1
    after="$(fixture_state)"
    assert_eq "state after a corrupted archive" "$after" "$before"
}

test_verify_rejects_truncated_member() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" before actions_before out
    before="$(volume_fingerprint go-netmon_webui-data)"
    actions_before="$(stack_actions)" || return 1

    # Truncate the member and repair checksums.sha256 so only the manifest's
    # own record of the member can catch it. This is the case a naive
    # "does the file exist" check waves through.
    truncate -s 20 "$dir/volumes/webui.tar.gz"
    (cd "$dir" && find . -type f ! -name checksums.sha256 -print0 |
        sort -z | xargs -0 sha256sum >"$TEST_TMP/sums" && mv "$TEST_TMP/sums" checksums.sha256)

    expect_failure "truncated member" "$RESTORE" --from "$dir" --yes --no-safety-backup || return 1
    out="$OUT"
    assert_contains "explains the truncation" "$out" "truncated or modified" || return 1
    assert_eq "volume untouched" "$(volume_fingerprint go-netmon_webui-data)" "$before" || return 1
    assert_stack_untouched_since "stack was never stopped" "$actions_before" || return 1
}

test_verify_rejects_corrupt_member_body() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" size before out
    before="$(volume_fingerprint go-netmon_prometheus-data)"

    # Same length, different bytes, checksums regenerated: only the manifest's
    # SHA-256 distinguishes this from the real member.
    size="$(stat -c %s "$dir/volumes/metrics.tar.gz")"
    head -c "$size" /dev/zero >"$dir/volumes/metrics.tar.gz"
    (cd "$dir" && find . -type f ! -name checksums.sha256 -print0 |
        sort -z | xargs -0 sha256sum >"$TEST_TMP/sums" && mv "$TEST_TMP/sums" checksums.sha256)

    expect_failure "truncated member" "$RESTORE" --from "$dir" --yes --no-safety-backup || return 1
    out="$OUT"
    assert_contains "reports the SHA mismatch" "$out" "failed its SHA-256 check" || return 1
    assert_eq "volume untouched" "$(volume_fingerprint go-netmon_prometheus-data)" "$before"
}

test_verify_rejects_tampered_tree() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" out
    printf 'tampered\n' >>"$dir/config/config.yaml"
    expect_failure "bad archive" "$RESTORE" --from "$dir" --verify-only || return 1
    out="$OUT"
    assert_contains "reports tampering" "$out" "corrupt or has been modified"
}

test_verify_rejects_missing_member() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" out
    rm "$dir/volumes/grafana.tar.gz"
    expect_failure "bad archive" "$RESTORE" --from "$dir" --verify-only || return 1
    out="$OUT"
    assert_contains "reports the loss" "$out" "corrupt or has been modified"
}

test_verify_rejects_backup_without_checksums() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" out
    rm "$dir/checksums.sha256"
    expect_failure "bad archive" "$RESTORE" --from "$dir" --verify-only || return 1
    out="$OUT"
    assert_contains "refuses unverifiable archive" "$out" "unverifiable archive"
}

test_verify_rejects_future_schema() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" out
    jq '.schema_version = 99' "$dir/manifest.json" >"$TEST_TMP/m" && mv "$TEST_TMP/m" "$dir/manifest.json"
    (cd "$dir" && find . -type f ! -name checksums.sha256 -print0 |
        sort -z | xargs -0 sha256sum >"$TEST_TMP/sums" && mv "$TEST_TMP/sums" checksums.sha256)
    expect_failure "bad archive" "$RESTORE" --from "$dir" --verify-only || return 1
    out="$OUT"
    assert_contains "reports the schema" "$out" "newer than this tool supports"
}

test_verify_rejects_non_backup_directory() {
    local out
    expect_failure "not a backup" "$RESTORE" --from "$NETMON_REPO_ROOT" --verify-only || return 1
    out="$OUT"
    assert_contains "explains why" "$out" "no manifest.json"
}

# --- tests: restore -------------------------------------------------------

test_restore_refuses_without_yes() {
    make_backup b1 || fail "backup failed" || return 1
    printf 'MUTATED\n' >"$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"
    local before out
    before="$(volume_fingerprint go-netmon_webui-data)"

    expect_failure "no --yes" "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" || return 1
    out="$OUT"
    assert_contains "prints the plan" "$out" "RESTORE PLAN" || return 1
    assert_contains "names what it would destroy" "$out" "go-netmon_webui-data" || return 1
    assert_contains "says what the volume holds" "$out" "devices, profiles, MIB assignments" || return 1
    assert_contains "tells the operator how to proceed" "$out" "Re-run with --yes" || return 1
    assert_eq "nothing changed" "$(volume_fingerprint go-netmon_webui-data)" "$before"
}

test_restore_round_trip_restores_contents() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"
    local want_webui want_poller want_metrics want_grafana
    want_webui="$(volume_fingerprint go-netmon_webui-data)"
    want_poller="$(volume_fingerprint go-netmon_go-netmon-data)"
    want_metrics="$(volume_fingerprint go-netmon_prometheus-data)"
    want_grafana="$(volume_fingerprint go-netmon_grafana-data)"

    # Simulate a redeploy: every volume wiped, plus a stray file that must not
    # survive - a restore is a replacement, not a merge.
    local v
    for v in webui-data go-netmon-data prometheus-data grafana-data; do
        rm -rf "${FAKE_DOCKER_ROOT:?}/volumes/go-netmon_$v/data"
        mkdir -p "$FAKE_DOCKER_ROOT/volumes/go-netmon_$v/data"
    done
    printf 'leftover\n' >"$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/leftover"
    printf 'wrong config\n' >"$NETMON_REPO_ROOT/config.yaml"

    "$RESTORE" --from "$dir" --yes --no-safety-backup --allow-tree-overwrite \
        >/dev/null 2>&1 || fail "restore failed" || return 1

    assert_eq "webui restored" "$(volume_fingerprint go-netmon_webui-data)" "$want_webui" || return 1
    assert_eq "poller restored" "$(volume_fingerprint go-netmon_go-netmon-data)" "$want_poller" || return 1
    assert_eq "metrics restored" "$(volume_fingerprint go-netmon_prometheus-data)" "$want_metrics" || return 1
    assert_eq "grafana restored" "$(volume_fingerprint go-netmon_grafana-data)" "$want_grafana" || return 1
    assert_no_file "leftover removed" "$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/leftover" || return 1
    assert_eq "config restored" "$(cat "$NETMON_REPO_ROOT/config.yaml")" \
        "$(printf 'global:\n  default_poll_interval: 30')" || return 1
    assert_contains "stack brought back up" "$(cat "$FAKE_DOCKER_ROOT/actions")" "up"
}

test_restore_recreates_missing_volumes() {
    make_backup b1 || fail "backup failed" || return 1
    local want
    want="$(volume_fingerprint go-netmon_metrics 2>/dev/null || true)"
    want="$(volume_fingerprint go-netmon_prometheus-data)"

    # A full redeploy destroys the volumes entirely, not just their contents.
    rm -rf "${FAKE_DOCKER_ROOT:?}/volumes/go-netmon_prometheus-data"

    "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --no-safety-backup \
        --allow-tree-overwrite >/dev/null 2>&1 || fail "restore failed" || return 1
    assert_eq "volume recreated and filled" "$(volume_fingerprint go-netmon_prometheus-data)" "$want"
}

test_restore_only_metrics_leaves_config_alone() {
    make_backup b1 || fail "backup failed" || return 1
    printf 'MUTATED\n' >"$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"
    rm -rf "${FAKE_DOCKER_ROOT:?}/volumes/go-netmon_prometheus-data/data"
    mkdir -p "$FAKE_DOCKER_ROOT/volumes/go-netmon_prometheus-data/data"
    local keep
    keep="$(volume_fingerprint go-netmon_webui-data)"

    "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --only metrics --yes --no-safety-backup \
        >/dev/null 2>&1 || fail "restore failed" || return 1

    assert_file "metrics restored" "$FAKE_DOCKER_ROOT/volumes/go-netmon_prometheus-data/data/wal" || return 1
    assert_eq "webui deliberately untouched" "$(volume_fingerprint go-netmon_webui-data)" "$keep"
}

test_restore_skip_metrics_preserves_metric_history() {
    make_backup b1 || fail "backup failed" || return 1
    printf 'NEWER HISTORY\n' >"$FAKE_DOCKER_ROOT/volumes/go-netmon_prometheus-data/data/wal"
    local keep
    keep="$(volume_fingerprint go-netmon_prometheus-data)"

    "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --skip metrics --yes --no-safety-backup \
        --allow-tree-overwrite >/dev/null 2>&1 || fail "restore failed" || return 1

    assert_eq "metric history preserved" "$(volume_fingerprint go-netmon_prometheus-data)" "$keep" || return 1
    assert_file "webui still restored" "$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"
}

test_restore_rejects_project_mismatch() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" before out
    before="$(volume_fingerprint go-netmon_webui-data)"

    export NETMON_PROJECT="go-netmon-staging"
    expect_failure "project mismatch" "$RESTORE" --from "$dir" --yes --no-safety-backup || return 1
    export NETMON_PROJECT="go-netmon"
    assert_contains "explains the mismatch" "$OUT" "different compose project" || return 1
    assert_contains "names both projects" "$OUT" "go-netmon-staging" || return 1
    assert_eq "nothing changed" "$(volume_fingerprint go-netmon_webui-data)" "$before"
}

test_restore_allows_project_mismatch_with_force() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" v

    # Stand up an equivalently labelled second project for the override to
    # land in, which is what --force-project is actually for.
    for v in webui-data go-netmon-data prometheus-data grafana-data; do
        mkdir -p "$FAKE_DOCKER_ROOT/volumes/go-netmon-staging_$v/data"
        printf 'go-netmon-staging' >"$FAKE_DOCKER_ROOT/volumes/go-netmon-staging_$v/project"
    done

    NETMON_PROJECT=go-netmon-staging "$RESTORE" --from "$dir" --yes --no-safety-backup \
        --force-project --allow-tree-overwrite >/dev/null 2>&1 || fail "forced restore failed" || return 1
    assert_file "staging volume filled" \
        "$FAKE_DOCKER_ROOT/volumes/go-netmon-staging_webui-data/data/webui.db"
}

test_restore_rejects_target_missing_a_required_volume() {
    make_backup b1 || fail "backup failed" || return 1
    # A target deployment that no longer defines grafana-data is an
    # incompatible deployment, not something to half-apply.
    printf '%s\n' webui-data go-netmon-data prometheus-data >"$FAKE_DOCKER_ROOT/compose-volumes"
    local out
    expect_failure "guarded restore" "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --no-safety-backup || return 1
    out="$OUT"
    assert_contains "names the missing volume" "$out" "does not define volume 'grafana-data'"
}

test_restore_rejects_component_absent_from_backup() {
    make_backup b1 --only metrics || fail "backup failed" || return 1
    local out
    expect_failure "absent component" "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --only webui --yes --no-safety-backup || return 1
    out="$OUT"
    assert_contains "explains what is present" "$out" "is not present in this backup"
}

test_restore_takes_a_safety_backup_first() {
    make_backup b1 || fail "backup failed" || return 1
    printf 'STATE TO PRESERVE\n' >"$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"

    "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --allow-tree-overwrite \
        >/dev/null 2>&1 || fail "restore failed" || return 1

    local safety
    safety="$(find "$NETMON_REPO_ROOT/backups" -maxdepth 1 -name 'pre-restore-*' -print -quit)"
    [ -n "$safety" ] || fail "no safety backup was created" || return 1
    assert_file "safety manifest" "$safety/manifest.json" || return 1

    # The pre-restore state must be recoverable from the safety backup, which
    # is the entire point of taking it.
    assert_archive_member_holds "safety backup holds the pre-restore state" \
        "$safety/volumes/webui.tar.gz" ./webui.db 'STATE TO PRESERVE' || return 1
}

test_restore_goes_on_when_only_the_safety_restart_failed() {
    make_backup b1 || fail "backup failed" || return 1
    local out before
    before="$(volume_fingerprint go-netmon_webui-data)"
    printf 'STATE TO PRESERVE\n' >"$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"
    printf '1\n' >"$FAKE_DOCKER_ROOT/start-status"
    : >"$FAKE_DOCKER_ROOT/log"
    out="$("$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --allow-tree-overwrite 2>&1)" ||
        fail "restore failed: $out" || return 1
    assert_contains "says that it goes on" "$out" "the safety backup is complete; the restore continues" || return 1
    assert_eq "data restored" "$(volume_fingerprint go-netmon_webui-data)" "$before" || return 1
    # A service that failed to start can still come up, so the restore stops
    # the whole set that ran before, as the safety backup did.
    assert_eq "both stops name the same services" \
        "$(grep -o ' stop .*' "$FAKE_DOCKER_ROOT/log" | sort | uniq -c | awk '{print $1}')" "2" || return 1
    assert_eq "running services" \
        "$(sort "$FAKE_DOCKER_ROOT/running" | tr '\n' ' ')" "go-netmon grafana prometheus webui "
}

# The safety backup stops and starts a service that came up after the restore
# listed the running ones, so the restore must stop that service too.
test_restore_stops_a_service_that_starts_before_the_safety_backup() {
    make_backup b1 || fail "backup failed" || return 1
    local out before
    before="$(volume_fingerprint go-netmon_webui-data)"
    printf 'STATE TO PRESERVE\n' >"$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"
    printf 'go-netmon\n' >"$FAKE_DOCKER_ROOT/running"
    printf 'webui\n' >"$FAKE_DOCKER_ROOT/late-service"
    : >"$FAKE_DOCKER_ROOT/log"
    out="$("$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --allow-tree-overwrite 2>&1)" ||
        fail "restore failed: $out" || return 1
    assert_eq "the service started between the two listings" \
        "$([ -e "$FAKE_DOCKER_ROOT/late-service" ] || echo yes)" "yes" || return 1
    # The last stop or start before the first import decides what is running
    # while the data is replaced.
    assert_eq "services stopped before the data is replaced" \
        "$(awk '/find \/dst/ {exit} / (stop|start) / {last = $0} END {sub(/.* (stop|start) /, last ~ / stop / ? "stop " : "start ", last); print last}' \
            "$FAKE_DOCKER_ROOT/log")" "stop go-netmon webui" || return 1
    assert_contains "says what it stops" "$out" "stopping services: go-netmon webui" || return 1
    assert_eq "data restored" "$(volume_fingerprint go-netmon_webui-data)" "$before"
}

test_restore_stops_restarting_and_paused_services() {
    make_backup b1 || fail "backup failed" || return 1
    local out
    set_mixed_states
    : >"$FAKE_DOCKER_ROOT/log"
    out="$("$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --allow-tree-overwrite \
        --no-safety-backup 2>&1)" || fail "restore failed: $out" || return 1
    assert_eq "stopped before the data is replaced" "$(last_action_before 'find /dst')" \
        "stop go-netmon webui prometheus"
}

# assert_restore_stops_when_listing_fails N makes the Nth service listing of a
# restore fail, and checks that the restore ends before it replaces any data.
assert_restore_stops_when_listing_fails() {
    local before
    printf 'STATE TO PRESERVE\n' >"$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"
    before="$(volume_fingerprint go-netmon_webui-data)"
    printf '%s\n' "$1" >"$FAKE_DOCKER_ROOT/ps-fail-at"
    : >"$FAKE_DOCKER_ROOT/log"
    expect_failure "restore with an unknown set of running services" \
        "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --allow-tree-overwrite || return 1
    assert_eq "the listing failed" "$([ -e "$FAKE_DOCKER_ROOT/ps-fail-at" ] || echo yes)" "yes" || return 1
    assert_contains "refusal message" "$OUT" "could not list the running services; refusing to overwrite" || return 1
    assert_eq "no import" "$(grep -c 'find /dst' "$FAKE_DOCKER_ROOT/log")" "0" || return 1
    assert_eq "nothing changed" "$(volume_fingerprint go-netmon_webui-data)" "$before"
}

test_restore_stops_when_services_cannot_be_listed_before_the_safety_backup() {
    make_backup b1 || fail "backup failed" || return 1
    assert_restore_stops_when_listing_fails 1 || return 1
    assert_eq "no service stopped" "$(grep -c ' stop ' "$FAKE_DOCKER_ROOT/log")" "0"
}

# The listings are: restore.sh, two in its safety backup, then restore.sh again.
test_restore_stops_when_services_cannot_be_listed_after_the_safety_backup() {
    make_backup b1 || fail "backup failed" || return 1
    printf 'go-netmon\n' >"$FAKE_DOCKER_ROOT/running"
    printf 'webui\n' >"$FAKE_DOCKER_ROOT/late-service"
    assert_restore_stops_when_listing_fails 4 || return 1
    assert_contains "the safety backup ran" "$(ls "$NETMON_REPO_ROOT/backups")" "pre-restore" || return 1
    assert_eq "running services" \
        "$(sort "$FAKE_DOCKER_ROOT/running" | tr '\n' ' ')" "go-netmon webui "
}

# Status 3 can also come from a command inside a backup that is not complete.
test_restore_refuses_an_incomplete_safety_backup() {
    make_backup b1 || fail "backup failed" || return 1
    local before
    before="$(volume_fingerprint go-netmon_webui-data)"
    fail_compression 3
    PATH="$FAKE_DOCKER_ROOT/bin:$PATH" expect_failure "restore without a safety copy" \
        "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --allow-tree-overwrite || return 1
    assert_contains "refusal message" "$OUT" "safety backup failed; refusing to overwrite" || return 1
    assert_eq "nothing changed" "$(volume_fingerprint go-netmon_webui-data)" "$before"
}

test_restore_warns_when_webui_and_poller_are_split() {
    make_backup b1 || fail "backup failed" || return 1
    local out
    out="$("$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --only webui 2>&1)" || true
    assert_contains "warns about the coupling" "$out" "restoring 'webui' and 'poller' separately"
}

test_restore_rejects_foreign_containers_in_project() {
    make_backup b1 || fail "backup failed" || return 1
    # Exited, so the ownership query needs ps -a to see it.
    printf '%s go-netmon %s exited\n' theirs1 /elsewhere/docker-compose.yml \
        >>"$FAKE_DOCKER_ROOT/containers"
    local before out
    before="$(volume_fingerprint go-netmon_webui-data)"
    expect_failure "guarded restore" "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --no-safety-backup || return 1
    out="$OUT"
    assert_contains "refusal message" "$out" "does not own" || return 1
    assert_eq "nothing changed" "$(volume_fingerprint go-netmon_webui-data)" "$before"
}

test_restore_never_touches_unlabelled_lookalike() {
    make_backup b1 || fail "backup failed" || return 1
    local before
    before="$(volume_fingerprint go-netmon-data)"
    "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --no-safety-backup \
        --allow-tree-overwrite >/dev/null 2>&1 || fail "restore failed" || return 1
    assert_eq "stray volume untouched" "$(volume_fingerprint go-netmon-data)" "$before" || return 1
    assert_contains "stray still holds its marker" \
        "$(cat "$FAKE_DOCKER_ROOT/volumes/go-netmon-data/data/stray")" "DO NOT TOUCH"
}

test_restore_requires_a_source() {
    local out
    expect_failure "no source" "$RESTORE" --yes || return 1
    out="$OUT"
    assert_contains "asks for --from" "$out" "--from is required"
}

test_restore_rejects_conflicting_selectors() {
    make_backup b1 || fail "backup failed" || return 1
    local out
    expect_failure "conflicting selectors" "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --only webui --skip metrics || return 1
    out="$OUT"
    assert_contains "explains the conflict" "$out" "mutually exclusive"
}

# Tests for the MIB source tree: carried, restored byte for byte, and not overwritten by accident.

test_backup_includes_the_mib_tree() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" m

    assert_file "tree member" "$dir/trees/mibs.tar.gz" || return 1
    assert_eq "one tree recorded" "$(jq '.trees | length' "$dir/manifest.json")" "1" || return 1

    m="$(jq -r '.trees[0]' "$dir/manifest.json")"
    assert_eq "component" "$(jq -r .component <<<"$m")" "mibs" || return 1
    assert_eq "source path" "$(jq -r .source_path <<<"$m")" "$MIB_TREE" || return 1
    assert_eq "mount target" "$(jq -r .mount_target <<<"$m")" "/app/mibs" || return 1
    assert_eq "member" "$(jq -r .member <<<"$m")" "trees/mibs.tar.gz" || return 1
    assert_eq "file count" "$(jq -r .files <<<"$m")" "5" || return 1

    # The manifest's checksum must be the checksum of the member as written,
    # or verification is checking the archive against itself.
    assert_eq "sha256 matches the member" "$(jq -r .sha256 <<<"$m")" \
        "$(sha256sum "$dir/trees/mibs.tar.gz" | cut -d' ' -f1)" || return 1
    assert_eq "entry count matches the member" "$(jq -r .entries <<<"$m")" \
        "$(tar -tzf "$dir/trees/mibs.tar.gz" | wc -l)" || return 1

    assert_eq "mibs is a component of the archive" \
        "$(jq -r '.components | index("mibs") != null' "$dir/manifest.json")" "true" || return 1
    (cd "$dir" && sha256sum --quiet -c checksums.sha256) ||
        fail "checksums.sha256 does not cover the tree member correctly" || return 1
}

test_backup_mib_member_reproduces_the_tree_exactly() {
    make_backup b1 || fail "backup failed" || return 1
    local out="$TEST_TMP/extracted"
    mkdir -p "$out"
    tar -C "$out" -xzf "$NETMON_REPO_ROOT/backups/b1/trees/mibs.tar.gz" ||
        fail "tree member is not a readable gzip tar" || return 1

    # Nested directories and the dotfile must all survive; a tree that loses
    # .import-marker or mibs/cisco/ would still "extract fine".
    assert_file "nested file" "$out/standard/IF-MIB.txt" || return 1
    assert_file "hand-added file" "$out/standard/INET-ADDRESS-MIB.txt" || return 1
    assert_file "vendor file" "$out/cisco/CISCO-BGP4-MIB.my" || return 1
    assert_file "dotfile" "$out/.import-marker" || return 1
    assert_eq "extracted tree is identical to the source" \
        "$(tree_fingerprint "$out")" "$(tree_fingerprint "$MIB_TREE")"
}

test_backup_only_mibs_carries_just_the_tree() {
    make_backup b1 --only mibs || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"
    assert_eq "no volumes" "$(jq '.volumes | length' "$dir/manifest.json")" "0" || return 1
    assert_eq "one tree" "$(jq '.trees | length' "$dir/manifest.json")" "1" || return 1
    assert_no_file "no volume members" "$dir/volumes/webui.tar.gz" || return 1
    # config files are still captured for reference, but not as restorable.
    assert_eq "config not restorable" \
        "$(jq -r '[.config_files[].restorable] | unique | join(",")' "$dir/manifest.json")" "false"
}

test_backup_fails_when_the_mib_tree_is_missing() {
    rm -rf "${MIB_TREE:?}"
    expect_failure "missing tree" "$BACKUP" --name b1 || return 1
    assert_contains "names the path" "$OUT" "MIB source tree not found" || return 1
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1" || return 1
    # The failure lands in preflight, so the action log must be empty.
    assert_stack_never_touched "stack was never stopped" || return 1
}

test_backup_fails_when_the_mib_tree_is_empty() {
    rm -rf "${MIB_TREE:?}"
    mkdir -p "$MIB_TREE"
    expect_failure "empty tree" "$BACKUP" --name b1 || return 1
    assert_contains "explains why" "$OUT" "holds no files" || return 1
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1"
}

test_backup_fails_when_compose_mounts_no_mib_tree() {
    write_services_json
    expect_failure "no mount" "$BACKUP" --name b1 || return 1
    assert_contains "names the mount point" "$OUT" "/app/mibs" || return 1
    assert_contains "offers --skip mibs" "$OUT" "--skip mibs" || return 1
    assert_contains "offers the override" "$OUT" "NETMON_MIB_TREE=" || return 1
    assert_contains "is fatal, not a guess" "$OUT" "cannot resolve the MIB source tree" || return 1
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1"
}

test_backup_without_mibs_ignores_an_unresolvable_tree() {
    # Deployments that mount no MIB tree are legitimate; --skip mibs must be a
    # real way out rather than advice the tool then ignores.
    write_services_json
    make_backup b1 --skip mibs || fail "backup failed" || return 1
    assert_eq "no trees" "$(jq '.trees | length' "$NETMON_REPO_ROOT/backups/b1/manifest.json")" "0" || return 1
    assert_no_file "no tree member" "$NETMON_REPO_ROOT/backups/b1/trees"
}

test_backup_rejects_conflicting_mib_mounts() {
    # Two services mounting different host directories at /app/mibs: backing up
    # one and restoring over the other would silently give them different MIB
    # sources, so it is refused rather than resolved by picking.
    mkdir -p "$TEST_TMP/other-mibs"
    cat >"$FAKE_DOCKER_ROOT/services.json" <<EOF
{"services":{
  "go-netmon":{"volumes":[{"type":"bind","source":"$MIB_TREE","target":"/app/mibs","read_only":true}],"image":"go-netmon:latest"},
  "webui":{"volumes":[{"type":"bind","source":"$TEST_TMP/other-mibs","target":"/app/mibs","read_only":true}],"image":"go-netmon-webui:latest"},
  "prometheus":{"image":"prom/prometheus:latest"},
  "grafana":{"image":"grafana/grafana:latest"}}}
EOF
    expect_failure "conflicting mounts" "$BACKUP" --name b1 || return 1
    assert_contains "explains the conflict" "$OUT" "conflicting MIB source directories" || return 1
    assert_contains "lists both candidates" "$OUT" "$TEST_TMP/other-mibs" || return 1
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1"
}

test_backup_honours_an_explicit_mib_tree_path() {
    mkdir -p "$TEST_TMP/elsewhere/vendor"
    printf 'ELSEWHERE-MIB\n' >"$TEST_TMP/elsewhere/vendor/ELSEWHERE-MIB.txt"

    NETMON_MIB_TREE="$TEST_TMP/elsewhere" make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"
    assert_eq "records the overridden path" \
        "$(jq -r '.trees[0].source_path' "$dir/manifest.json")" "$TEST_TMP/elsewhere" || return 1
    assert_eq "files from the override" "$(jq -r '.trees[0].files' "$dir/manifest.json")" "1" || return 1
    assert_archive_has_member "member holds the overridden tree" \
        "$dir/trees/mibs.tar.gz" 'ELSEWHERE-MIB.txt' || return 1
}

test_backup_rejects_an_unsafe_mib_tree_path() {
    # The repository root, not a system directory: if this guard were ever
    # broken, the worst outcome is that the throwaway fixture gets archived.
    # A test that only fails safely because of filesystem permissions is not a
    # test of the guard, it is a test of who you happen to be running as.
    expect_failure "repository root" env NETMON_MIB_TREE="$NETMON_REPO_ROOT" \
        "$BACKUP" --name b1 || return 1
    assert_contains "refuses the path" "$OUT" "refusing to use the repository root" || return 1
    assert_no_file "no output written" "$NETMON_REPO_ROOT/backups/b1"
}

test_verify_rejects_truncated_mib_member() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1" before actions_before out
    before="$(tree_fingerprint "$MIB_TREE")"
    actions_before="$(stack_actions)" || return 1

    # Truncate and repair checksums.sha256, so only the manifest's own record of
    # the member can catch it - the case a "does the file exist" check waves
    # through and then fails halfway through deleting the operator's MIBs.
    truncate -s 20 "$dir/trees/mibs.tar.gz"
    (cd "$dir" && find . -type f ! -name checksums.sha256 -print0 |
        sort -z | xargs -0 sha256sum >"$TEST_TMP/sums" && mv "$TEST_TMP/sums" checksums.sha256)

    expect_failure "truncated tree member" "$RESTORE" --from "$dir" --yes \
        --no-safety-backup --allow-tree-overwrite || return 1
    out="$OUT"
    assert_contains "explains the truncation" "$out" "truncated or modified" || return 1
    assert_contains "names the tree member" "$out" "trees/mibs.tar.gz" || return 1
    assert_eq "tree untouched" "$(tree_fingerprint "$MIB_TREE")" "$before" || return 1
    assert_stack_untouched_since "stack was never stopped" "$actions_before" || return 1
}

test_restore_refuses_a_populated_tree_without_the_gate() {
    make_backup b1 || fail "backup failed" || return 1
    printf 'LOCAL-ONLY-MIB\n' >"$MIB_TREE/standard/LOCAL-ONLY-MIB.txt"
    local before before_vol actions_before out
    before="$(tree_fingerprint "$MIB_TREE")"
    before_vol="$(volume_fingerprint go-netmon_webui-data)"
    actions_before="$(stack_actions)" || return 1

    expect_failure "no --allow-tree-overwrite" "$RESTORE" \
        --from "$NETMON_REPO_ROOT/backups/b1" --yes --no-safety-backup || return 1
    out="$OUT"
    assert_contains "names the gate" "$out" "--allow-tree-overwrite" || return 1
    assert_contains "offers the alternative" "$out" "--skip mibs" || return 1
    assert_contains "says it is a working tree" "$out" "part of your working tree" || return 1
    assert_contains "refuses explicitly" "$out" "refusing to overwrite a non-empty MIB source tree" || return 1

    assert_eq "tree untouched" "$(tree_fingerprint "$MIB_TREE")" "$before" || return 1
    # The gate must fire before anything else is touched, so a missing flag
    # costs a re-run and not a half-applied restore.
    assert_eq "volumes untouched" "$(volume_fingerprint go-netmon_webui-data)" \
        "$before_vol" || return 1
    assert_stack_untouched_since "stack was never stopped" "$actions_before" || return 1
    assert_eq "no safety backup was taken" \
        "$(find "$NETMON_REPO_ROOT/backups" -maxdepth 1 -name 'pre-restore-*' | wc -l)" "0"
}

test_restore_plan_states_the_tree_overwrite() {
    make_backup b1 || fail "backup failed" || return 1
    local out
    out="$("$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" 2>&1)" || true

    assert_contains "names the destination" "$out" "tree    $MIB_TREE" || return 1
    assert_contains "says it is not a volume" "$out" "HOST DIRECTORY in your working tree" || return 1
    assert_contains "states wholesale replacement" "$out" "EMPTIED first" || return 1
    assert_contains "says files are deleted, not merged" "$out" "deleted, not merged" || return 1
    assert_contains "shows the current occupancy" "$out" "current: 5 files" || return 1
    assert_contains "says where the path came from" "$out" "compose bind mount at /app/mibs" || return 1
    assert_contains "states the gate" "$out" "requires --allow-tree-overwrite" || return 1
    assert_contains "tells the operator how to proceed" "$out" "Re-run with --yes" || return 1
}

# The restore plan's current: size comes from volume_bytes; assert its value.
test_restore_plan_reports_what_a_volume_actually_holds() {
    make_backup b1 || fail "backup failed" || return 1

    # A volume with contents worth noticing. Seeded here rather than relying on
    # the fixture's few bytes, so "0 B" and the real figure cannot round to the
    # same string.
    local vol="$FAKE_DOCKER_ROOT/volumes/go-netmon_prometheus-data/data"
    head -c 40000 /dev/zero >"$vol/chunk-01" || fail "seeding the volume failed" || return 1

    local out want
    out="$("$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" 2>&1)" || true
    want="$(du -sb "$vol" | cut -f1)"

    assert_contains "reports the volume's real occupancy" "$out" \
        "current: $(awk -v b="$want" 'BEGIN { printf "%.1f KB", b / 1024 }')" || return 1

    # The positive control above would also pass if the figure happened to be
    # right for the wrong reason, so the failing shape is named outright: 0 B
    # for a populated volume is the answer a swallowed helper-container failure
    # produces.
    case "$out" in
    *"current: 0 B"*)
        fail "the plan reports a populated volume as 0 B, so a destructive restore reads as harmless
--- output ---
$out
---------------"
        return 1
        ;;
    esac
}

test_restore_replaces_the_mib_tree_wholesale() {
    make_backup b1 || fail "backup failed" || return 1
    local want
    want="$(tree_fingerprint "$MIB_TREE")"

    # A working tree that has drifted since the backup: a module added, one the
    # backup holds deleted, and one edited.
    printf 'ADDED-AFTER-BACKUP\n' >"$MIB_TREE/standard/ADDED-MIB.txt"
    rm "$MIB_TREE/standard/INET-ADDRESS-MIB.txt"
    printf 'EDITED\n' >"$MIB_TREE/cisco/CISCO-BGP4-MIB.my"

    "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --no-safety-backup \
        --allow-tree-overwrite >/dev/null 2>&1 || fail "restore failed" || return 1

    assert_eq "tree restored exactly" "$(tree_fingerprint "$MIB_TREE")" "$want" || return 1
    assert_file "deleted module came back" "$MIB_TREE/standard/INET-ADDRESS-MIB.txt" || return 1
    assert_eq "edited module reverted" "$(cat "$MIB_TREE/cisco/CISCO-BGP4-MIB.my")" \
        "CISCO-BGP4-MIB DEFINITIONS ::= BEGIN" || return 1
    # Replacement, not merge: a module the backup does not hold must not
    # survive, or the deployment resolves against a set matching neither side.
    assert_no_file "post-backup addition removed" "$MIB_TREE/standard/ADDED-MIB.txt"
}

test_restore_writes_the_tree_to_an_alternate_destination() {
    make_backup b1 || fail "backup failed" || return 1
    local want elsewhere="$TEST_TMP/restored-mibs"
    want="$(tree_fingerprint "$MIB_TREE")"
    mkdir -p "$elsewhere"
    printf 'stale\n' >"$elsewhere/stale.txt"

    local out
    out="$("$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --only mibs --yes \
        --no-safety-backup --allow-tree-overwrite --mib-tree "$elsewhere" 2>&1)" ||
        fail "restore failed" || return 1

    assert_contains "warns the destination differs" "$out" "will be restored into" || return 1
    assert_eq "alternate destination filled" "$(tree_fingerprint "$elsewhere")" "$want" || return 1
    assert_no_file "stale file removed" "$elsewhere/stale.txt" || return 1
    assert_eq "the real tree was left alone" "$(tree_fingerprint "$MIB_TREE")" "$want"
}

test_restore_into_an_empty_tree_needs_no_gate() {
    make_backup b1 || fail "backup failed" || return 1
    local want fresh="$TEST_TMP/fresh-mibs"
    want="$(tree_fingerprint "$MIB_TREE")"

    # The fresh-host disaster path: nothing is destroyed, so nothing is gated.
    local out
    out="$("$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --only mibs --yes \
        --mib-tree "$fresh" 2>&1)" || fail "restore into an empty destination failed" || return 1

    assert_eq "tree created and filled" "$(tree_fingerprint "$fresh")" "$want" || return 1
    assert_contains "says the safety copy was pointless" "$out" "nothing to preserve" || return 1
}

test_restore_skip_mibs_leaves_the_tree_untouched() {
    make_backup b1 || fail "backup failed" || return 1
    printf 'LOCAL-ONLY-MIB\n' >"$MIB_TREE/standard/LOCAL-ONLY-MIB.txt"
    local keep
    keep="$(tree_fingerprint "$MIB_TREE")"

    "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --skip mibs --yes --no-safety-backup \
        >/dev/null 2>&1 || fail "restore failed" || return 1

    assert_eq "tree preserved" "$(tree_fingerprint "$MIB_TREE")" "$keep" || return 1
    assert_file "local addition survived" "$MIB_TREE/standard/LOCAL-ONLY-MIB.txt" || return 1
    assert_file "other components still restored" \
        "$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"
}

test_restore_safety_backup_captures_the_mib_tree() {
    make_backup b1 || fail "backup failed" || return 1
    printf 'MIB TO PRESERVE\n' >"$MIB_TREE/standard/UNSAVED-MIB.txt"

    "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" --yes --allow-tree-overwrite \
        >/dev/null 2>&1 || fail "restore failed" || return 1

    local safety
    safety="$(find "$NETMON_REPO_ROOT/backups" -maxdepth 1 -name 'pre-restore-*' -print -quit)"
    [ -n "$safety" ] || fail "no safety backup was created" || return 1
    assert_file "safety tree member" "$safety/trees/mibs.tar.gz" || return 1

    # The whole point of the gate is that the mistake is recoverable: a module
    # added since the backup must be inside the safety copy.
    assert_archive_member_holds "safety backup holds the pre-restore MIB tree" \
        "$safety/trees/mibs.tar.gz" ./standard/UNSAVED-MIB.txt 'MIB TO PRESERVE' || return 1
    assert_no_file "and was genuinely replaced" "$MIB_TREE/standard/UNSAVED-MIB.txt"
}

# check_restore_guards_entry checks that the only entry of the MIB tree,
# "$MIB_TREE/only", is refused without the gate and saved with it. The backup b1
# holds the original tree.
check_restore_guards_entry() {
    local actions_before volume_before safety
    actions_before="$(stack_actions)" || return 1
    volume_before="$(volume_fingerprint go-netmon_webui-data)"

    expect_failure "no --allow-tree-overwrite" "$RESTORE" \
        --from "$NETMON_REPO_ROOT/backups/b1" --yes || return 1
    assert_contains "refuses explicitly" "$OUT" "refusing to overwrite a non-empty MIB source tree" || return 1
    assert_eq "tree untouched" "$(ls -A "$MIB_TREE")" "only" || return 1
    assert_eq "volumes untouched" "$(volume_fingerprint go-netmon_webui-data)" "$volume_before" || return 1
    assert_stack_untouched_since "stack was never stopped" "$actions_before" || return 1
    assert_eq "no safety backup was taken" \
        "$(find "$NETMON_REPO_ROOT/backups" -maxdepth 1 -name 'pre-restore-*' | wc -l)" "0" || return 1

    assert_ok "restore with the gate" "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" \
        --yes --allow-tree-overwrite || return 1
    safety="$(find "$NETMON_REPO_ROOT/backups" -maxdepth 1 -name 'pre-restore-*' -print -quit)"
    [ -n "$safety" ] || fail "no safety backup was created" || return 1
    assert_archive_has_member "safety backup holds the entry" "$safety/trees/mibs.tar.gz" './only' || return 1
    assert_eq "tree replaced" "$(find "$MIB_TREE" -name only)" "" || return 1
    assert_file "tree restored" "$MIB_TREE/standard/IF-MIB.txt"
}

test_restore_guards_a_tree_with_only_a_symbolic_link() {
    make_backup b1 || fail "backup failed" || return 1
    rm -rf -- "${MIB_TREE:?}"
    mkdir -p "$MIB_TREE"
    ln -s /nonexistent/mibs "$MIB_TREE/only"
    check_restore_guards_entry
}

test_restore_guards_a_tree_with_only_an_empty_directory() {
    make_backup b1 || fail "backup failed" || return 1
    rm -rf -- "${MIB_TREE:?}"
    mkdir -p "$MIB_TREE/only"
    check_restore_guards_entry
}

test_restore_refuses_an_unsafe_tree_destination() {
    make_backup b1 || fail "backup failed" || return 1
    local before actions_before out
    before="$(tree_fingerprint "$MIB_TREE")"
    actions_before="$(stack_actions)" || return 1

    # Without --yes: the check fires in stage 3, before any directory is emptied.
    expect_failure "system directory" "$RESTORE" --from "$NETMON_REPO_ROOT/backups/b1" \
        --only mibs --mib-tree /usr || return 1
    out="$OUT"
    assert_contains "refuses the path" "$out" "refusing to use a system directory" || return 1
    # Distinguishes the refusal from the ordinary "you did not pass --yes" exit.
    case "$out" in
    *"RESTORE PLAN"*) fail "got as far as printing a plan for /usr" || return 1 ;;
    esac
    assert_eq "tree untouched" "$(tree_fingerprint "$MIB_TREE")" "$before" || return 1
    assert_stack_untouched_since "stack was never stopped" "$actions_before" || return 1
}

test_restore_accepts_a_schema_1_backup_without_trees() {
    # Archives taken before the MIB tree was covered must still restore. They
    # carry no trees[] at all, and nothing may go looking for one.
    make_backup b1 --skip mibs || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"
    jq 'del(.trees) | .schema_version = 1' "$dir/manifest.json" >"$TEST_TMP/m" &&
        mv "$TEST_TMP/m" "$dir/manifest.json"
    (cd "$dir" && find . -type f ! -name checksums.sha256 -print0 |
        sort -z | xargs -0 sha256sum >"$TEST_TMP/sums" && mv "$TEST_TMP/sums" checksums.sha256)

    "$RESTORE" --from "$dir" --yes --no-safety-backup >/dev/null 2>&1 ||
        fail "a schema-1 archive did not restore" || return 1
    assert_file "volumes still restored" \
        "$FAKE_DOCKER_ROOT/volumes/go-netmon_webui-data/data/webui.db"
}

# The manifest records each image id the backup was produced by.
test_backup_records_the_image_id_of_every_service() {
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"
    assert_eq "four services recorded" \
        "$(jq '.images | length' "$dir/manifest.json")" "4" || return 1
    assert_eq "every service records a well-formed image id" \
        "$(jq '[.images[] | select(.image_id | test("^sha256:[0-9a-f]{64}$"))] | length' \
            "$dir/manifest.json")" "4" || return 1
    assert_eq "one id per distinct image" \
        "$(jq -r '[.images[].image_id] | unique | length' "$dir/manifest.json")" "4" || return 1
    # The id depends only on the image name; pin its value.
    assert_eq "the id is the hash of the image name alone" \
        "$(jq -r '.images[] | select(.image == "go-netmon:latest") | .image_id' "$dir/manifest.json")" \
        "sha256:$(printf '%s' 'go-netmon:latest' | sha256sum | cut -c1-64)" || return 1
}

# ImageID records an image the daemon lacks as an empty id; see netmon-stack.sh.
test_backup_records_an_empty_id_for_an_image_the_daemon_lacks() {
    grep -vxF 'prom/prometheus:latest' "$FAKE_DOCKER_ROOT/images" >"$TEST_TMP/images" &&
        mv "$TEST_TMP/images" "$FAKE_DOCKER_ROOT/images" ||
        fail "could not remove the image from the fake daemon" || return 1
    make_backup b1 || fail "backup failed" || return 1
    local dir="$NETMON_REPO_ROOT/backups/b1"
    # The ROW must exist. "select(...) | .image_id" prints nothing both for a
    # row with an empty id and for NO ROW AT ALL, so the assertion below cannot
    # tell "recorded as unknown" from "the service vanished from the manifest"
    # without this. Same empty-output ambiguity as an absence assertion with no
    # positive control.
    assert_eq "the service is still recorded" \
        "$(jq '[.images[] | select(.image == "prom/prometheus:latest")] | length' \
            "$dir/manifest.json")" "1" || return 1
    assert_eq "the absent image records an empty id" \
        "$(jq -r '.images[] | select(.image == "prom/prometheus:latest") | .image_id' \
            "$dir/manifest.json")" "" || return 1
    # Positive control: the other three images still have ids.
    assert_eq "the other three still record ids" \
        "$(jq '[.images[] | select(.image_id != "")] | length' "$dir/manifest.json")" "3" || return 1
}

# The manifest records daemon and compose versions; a refused query records "unknown".
test_backup_records_the_daemon_and_compose_versions() {
    make_backup b1 || fail "backup failed" || return 1
    local m="$NETMON_REPO_ROOT/backups/b1/manifest.json"
    assert_eq "daemon version recorded" \
        "$(jq -r '.host.docker_version' "$m")" "27.0.0" || return 1
    assert_eq "compose version recorded" \
        "$(jq -r '.host.compose_version' "$m")" "2.40.3" || return 1
}

# report_unmanaged_volumes enumerates volumes through
# "volume ls --format '{{.Name}}'" and names any that resemble a stack volume
# without carrying the project label. The fixture holds exactly one, the
# unlabelled look-alike this tooling must never touch. Nothing asserted the
# report, so the ls arm could ignore its template.
test_backup_reports_the_unlabelled_lookalike_volume() {
    local out
    out="$("$BACKUP" --name b1 2>&1)" || fail "backup failed" || return 1
    assert_contains "warns about the look-alike" "$out" "go-netmon-data  (project=<none>)" || return 1
    assert_contains "says it is never touched" "$out" "never touched" || return 1
    # Positive control: a managed volume must not appear in the report.
    case "$out" in
    *"go-netmon_webui-data  (project="*)
        fail "the report named a managed volume" || return 1 ;;
    esac
}

# The docker run arm checks mount target, :ro, --network none, --rm, -i and helper image.
test_fake_docker_run_refuses_an_unmodelled_invocation() {
    local root out failed=0
    root="$(mktemp -d)"
    mkdir -p "$root/volumes/vol/data"
    printf 'contents\n' >"$root/volumes/vol/data/file"

    local img="$NETMON_HELPER_IMAGE"
    _fdr() { FAKE_DOCKER_ROOT="$root" "$FAKE_DOCKER" run "$@" 2>&1; }

    # --- positive controls, first: the three shapes production issues -----
    #
    # Before any refusal, so that everything below is the stub reading its
    # argv and not a stub that refuses whatever it is handed.
    if ! out="$(_fdr --rm --network none -v vol:/src:ro "$img" \
        sh -c 'du -sb /src 2>/dev/null | cut -f1')" || [ -z "$out" ]; then
        fail "the fake refused the size probe production issues: $out" || failed=1
    fi
    if ! FAKE_DOCKER_ROOT="$root" "$FAKE_DOCKER" run --rm --network none -v vol:/src:ro "$img" \
        tar -C /src --numeric-owner -cf - . >"$root/archive.tar" 2>"$root/err"; then
        fail "the fake refused the export production issues: $(cat "$root/err")" || failed=1
    fi
    # Round trip, so the import's positive control is fed a real archive: an
    # empty stdin fails inside tar and would report the stub refusing when it
    # had not.
    rm -f "$root/volumes/vol/data/file"
    if ! out="$(FAKE_DOCKER_ROOT="$root" "$FAKE_DOCKER" run --rm -i --network none \
        -v vol:/dst "$img" \
        sh -c 'find /dst -mindepth 1 -delete && tar -C /dst --numeric-owner -xf -' \
        <"$root/archive.tar" 2>&1)"; then
        fail "the fake refused the import production issues: $out" || failed=1
    fi
    assert_file "the round trip restored the volume" "$root/volumes/vol/data/file" || failed=1

    # --- each ignored semantic, one at a time ----------------------------
    if out="$(_fdr --network none -v vol:/src:ro "$img" tar -C /src --numeric-owner -cf - .)"; then
        fail "the fake ran a helper container with no --rm: $out" || failed=1
    fi
    if out="$(_fdr --rm -v vol:/src:ro "$img" tar -C /src --numeric-owner -cf - .)"; then
        fail "the fake ran a helper container with no --network none: $out" || failed=1
    fi
    if out="$(_fdr --rm --network bridge -v vol:/src:ro "$img" tar -C /src --numeric-owner -cf - .)"; then
        fail "the fake ran a helper container on a network other than none: $out" || failed=1
    fi
    if out="$(_fdr --rm --network none -v vol:/src "$img" tar -C /src --numeric-owner -cf - .)"; then
        fail "the fake exported through a mount that is not read-only: $out" || failed=1
    fi
    if out="$(_fdr --rm --network none -v vol:/dst:ro "$img" tar -C /src --numeric-owner -cf - .)"; then
        fail "the fake exported a volume mounted at /dst: $out" || failed=1
    fi
    if out="$(_fdr --rm --network none -v vol "$img" tar -C /src --numeric-owner -cf - .)"; then
        fail "the fake accepted a -v naming no target: $out" || failed=1
    fi
    if out="$(_fdr --rm --network none -v vol:/src:ro -v vol:/dst "$img" tar -C /src --numeric-owner -cf - .)"; then
        fail "the fake accepted two -v mounts: $out" || failed=1
    fi
    if out="$(_fdr --rm --network none -v vol:/src:ro not-the-pinned-image \
        tar -C /src --numeric-owner -cf - .)"; then
        fail "the fake accepted an image other than \$NETMON_HELPER_IMAGE: $out" || failed=1
    fi
    if out="$(_fdr --rm --network none --user 0:0 -v vol:/src:ro "$img" \
        tar -C /src --numeric-owner -cf - .)"; then
        fail "the fake ignored a flag it does not model: $out" || failed=1
    fi

    # The import needs a writable mount and -i, or the volume is left empty.
    if out="$(_fdr --rm -i --network none -v vol:/dst:ro "$img" \
        sh -c 'find /dst -mindepth 1 -delete && tar -C /dst --numeric-owner -xf -' </dev/null)"; then
        fail "the fake imported through a read-only mount: $out" || failed=1
    fi
    if out="$(_fdr --rm --network none -v vol:/dst "$img" \
        sh -c 'find /dst -mindepth 1 -delete && tar -C /dst --numeric-owner -xf -' </dev/null)"; then
        fail "the fake imported with no -i, so the container had no stdin: $out" || failed=1
    fi

    # Contains du -sb but is not the production command, so it must be refused.
    if out="$(_fdr --rm --network none -v vol:/src:ro "$img" sh -c 'du -sb /src')"; then
        fail "the fake answered a command that merely contains a modelled marker: $out" || failed=1
    fi

    # And the volume must still exist: every refusal above has to happen before
    # anything is deleted, or a stub that refuses correctly still destroyed the
    # data on the way.
    assert_file "the volume survived every refusal" "$root/volumes/vol/data/file" || failed=1

    rm -rf "$root"
    return "$failed"
}

# Stub arms must refuse before answering or acting.
test_fake_docker_refuses_before_it_answers_or_acts() {
    local root out failed=0
    root="$(mktemp -d)"
    printf '%s\n' webui-data go-netmon-data >"$root/compose-volumes"
    printf '%s\n' '{"services":{"go-netmon":{"image":"go-netmon:latest"},"webui":{"image":"go-netmon-webui:latest"}}}' \
        >"$root/services.json"
    printf '%s\n' go-netmon webui >"$root/running"

    _fd()     { FAKE_DOCKER_ROOT="$root" "$FAKE_DOCKER" "$@" 2>&1; }
    _fd_out() { FAKE_DOCKER_ROOT="$root" "$FAKE_DOCKER" "$@" 2>/dev/null; }

    # 1. An unmodelled compose up flag is refused before volumes are created.
    if out="$(_fd compose -p go-netmon -f /x.yml up --wait)"; then
        fail "the fake accepted a 'compose up' flag it does not model: $out" || failed=1
    fi
    if [ -d "$root/volumes" ]; then
        fail "the fake materialised volumes before refusing the invocation" || failed=1
    fi
    # A modelled flag with a trailing extra is still an invocation this stub
    # does not model, and must also refuse before creating anything.
    if out="$(_fd compose -p go-netmon -f /x.yml up --no-start junk)"; then
        fail "the fake accepted a trailing argument after 'up --no-start': $out" || failed=1
    fi
    if [ -d "$root/volumes" ]; then
        fail "the fake materialised volumes before refusing a trailing argument" || failed=1
    fi
    # Positive control: the modelled flag creates them.
    if ! out="$(_fd compose -p go-netmon -f /x.yml up --no-start)"; then
        fail "the fake rejected 'compose up --no-start': $out" || failed=1
    elif [ ! -d "$root/volumes/go-netmon_webui-data" ]; then
        fail "'compose up --no-start' created no volumes, so the ordering check proves nothing" || failed=1
    fi

    # 2. An empty status filter must not forge the none-seen sentinel.
    if out="$(_fd compose -p go-netmon -f /x.yml ps --services --filter status= --filter status=running)"; then
        fail "the fake accepted two status filters when the first was empty: $out" || failed=1
    fi
    if ! out="$(_fd compose -p go-netmon -f /x.yml ps --services --filter status=running)"; then
        fail "the fake rejected the ps query production issues: $out" || failed=1
    elif [ -z "$out" ]; then
        fail "the accepted ps query returned nothing, so the refusal above proves nothing" || failed=1
    fi

    # 2b. Every --status counts, and a state the stub does not model is refused.
    printf 'grafana\n' >"$root/paused"
    if ! out="$(_fd compose -p go-netmon -f /x.yml ps --services --status running --status paused)"; then
        fail "the fake rejected two states: $out" || failed=1
    fi
    case "$out" in *grafana*) ;; *) fail "the fake dropped the second state: $out" || failed=1 ;; esac
    if out="$(_fd compose -p go-netmon -f /x.yml ps --services --status running)"; then
        case "$out" in *grafana*) fail "the fake listed a paused service as running: $out" || failed=1 ;; esac
    fi
    if out="$(_fd compose -p go-netmon -f /x.yml ps --services --status exited)"; then
        fail "the fake accepted a state it does not model: $out" || failed=1
    fi
    if out="$(_fd compose -p go-netmon -f /x.yml ps --services --status)"; then
        fail "the fake accepted --status with no value: $out" || failed=1
    fi

    # 3. "compose version --short <extra>" must print NOTHING before refusing.
    #    backup.sh spells it "$(... || echo unknown)", which captures stdout
    #    from a command that then fails -- so an answer emitted before the
    #    refusal is an answer the caller keeps.
    if out="$(_fd_out compose version --short junk)"; then
        fail "the fake accepted an extra 'compose version' argument" || failed=1
    fi
    [ -z "$out" ] || fail "the fake printed a version before refusing: $out" || failed=1
    if ! out="$(_fd_out compose version --short)" || [ "$out" != "2.40.3" ]; then
        fail "the fake did not answer the plain 'compose version --short': $out" || failed=1
    fi

    # 4. Trailing arguments after a modelled "compose config" must be refused
    #    rather than ignored. Code-fixed in the same commit as the up/version
    #    ordering, and review noted it was the one of the four with no direct
    #    test -- a fix nothing exercises is a fix nobody can see regress.
    if out="$(_fd compose -p go-netmon -f /x.yml config --format json junk)"; then
        fail "the fake accepted a trailing argument after 'config --format json': $out" || failed=1
    fi
    if out="$(_fd compose -p go-netmon -f /x.yml config --volumes junk)"; then
        fail "the fake accepted a trailing argument after 'config --volumes': $out" || failed=1
    fi
    if ! out="$(_fd compose -p go-netmon -f /x.yml config --format json)" || [ -z "$out" ]; then
        fail "the fake did not answer the plain 'config --format json': $out" || failed=1
    fi

    # 5. Every project-scoped arm requires -p and -f.
    local scoped
    for scoped in "config --format json" "ps --services --filter status=running" "stop go-netmon" "up --no-start"; do
        # shellcheck disable=SC2086  # deliberate: each entry is an argv, not one word
        if out="$(_fd compose -f /x.yml $scoped)"; then
            fail "the fake answered '$scoped' with no -p project: $out" || failed=1
        fi
        # shellcheck disable=SC2086
        if out="$(_fd compose -p go-netmon $scoped)"; then
            fail "the fake answered '$scoped' with no -f compose file: $out" || failed=1
        fi
    done
    # Positive control: the same argv with both flags is accepted.
    if ! out="$(_fd compose -p go-netmon -f /x.yml ps --services --filter status=running)" || [ -z "$out" ]; then
        fail "the fake refused a fully scoped ps: $out" || failed=1
    fi

    # 6. "volume inspect" with no volume named is an error on a real daemon.
    if out="$(_fd volume inspect)"; then
        fail "the fake answered 'volume inspect' with no volume named: $out" || failed=1
    fi

    # 6b. compose start refuses a service the compose file does not define, as compose stop does.
    if out="$(_fd compose -p go-netmon -f /x.yml start bogus)"; then
        fail "the fake started a service the compose file does not define: $out" || failed=1
    fi
    if out="$(_fd compose -p go-netmon -f /x.yml start)"; then
        fail "the fake accepted 'compose start' with no services named: $out" || failed=1
    fi
    if out="$(_fd compose -p go-netmon -f /x.yml stop bogus)"; then
        fail "the fake stopped a service the compose file does not define: $out" || failed=1
    fi
    # Positive control: the real service names are accepted by both, and the
    # running set says so -- otherwise the refusals are a stub refusing all.
    if ! _fd compose -p go-netmon -f /x.yml start go-netmon webui >/dev/null; then
        fail "the fake refused a legitimate 'compose start'" || failed=1
    elif [ "$(tr '\n' ' ' <"$root/running")" != "go-netmon webui " ]; then
        fail "'compose start' did not record the services it was given: $(cat "$root/running")" || failed=1
    fi

    # 7. Every template the stub reads is pinned by a refusal.
    mkdir -p "$root/volumes/go-netmon_webui-data/data"
    printf 'go-netmon' >"$root/volumes/go-netmon_webui-data/project"
    printf '%s\n' go-netmon:latest >"$root/images"

    local case_desc bad_cmd
    while IFS='|' read -r case_desc bad_cmd; do
        [ -n "$case_desc" ] || continue
        # shellcheck disable=SC2086  # deliberate: each entry is an argv, not one word
        if out="$(_fd $bad_cmd)"; then
            fail "$case_desc: the fake answered a template it does not model: $out" || failed=1
        fi
    done <<'CASES'
top-level version|version --format {{.Bogus}}
volume ls|volume ls --format {{.Bogus}}
volume inspect|volume inspect --format {{.Bogus}} go-netmon_webui-data
image inspect|image inspect --format {{.Bogus}} go-netmon:latest
compose config value|compose -p go-netmon -f /x.yml config --format yaml
CASES

    # Positive control: the production template is answered with the right value.
    if ! out="$(_fd_out version --format '{{.Server.Version}}')" || [ "$out" != "27.0.0" ]; then
        fail "the fake did not answer the version template production uses: $out" || failed=1
    fi
    # Assert the value, not just non-empty output.
    if ! out="$(_fd_out volume ls --format '{{.Name}}')" \
        || [ "$(printf '%s' "$out" | tr '\n' ' ')" != "go-netmon_go-netmon-data go-netmon_webui-data" ]; then
        fail "'volume ls --format {{.Name}}' did not list the fixture's volumes: $out" || failed=1
    fi
    if ! out="$(_fd_out volume inspect --format '{{index .Labels "com.docker.compose.project"}}' go-netmon_webui-data)" \
        || [ "$out" != "go-netmon" ]; then
        fail "the fake did not answer the volume project template: $out" || failed=1
    fi
    if ! out="$(_fd_out image inspect --format '{{.Id}}' go-netmon:latest)" \
        || [ "$out" != "sha256:$(printf '%s' 'go-netmon:latest' | sha256sum | cut -c1-64)" ]; then
        fail "the fake did not answer the image id template: $out" || failed=1
    fi

    unset -f _fd _fd_out
    rm -rf "$root"
    [ "$failed" -eq 0 ]
}

# netmon-backup restores what backup.sh wrote, and the other way round, so the
# lists in netmon-stack.sh and in internal/backup/component.go must agree.
test_component_and_file_lists_match_netmon_backup() {
    local go_file="$SCRIPTS_DIR/../internal/backup/component.go" go_lists shell_lists
    # Prints "component NAME VOLUME DESCRIPTION" per component in restore order,
    # then each file list.
    go_lists="$(awk '
        function quoted(line, out) {
            while (match(line, /"[^"]*"/)) {
                out = out " " substr(line, RSTART + 1, RLENGTH - 2)
                line = substr(line, RSTART + RLENGTH)
            }
            return out
        }
        /^\tComponent[A-Za-z]+ +Component = "/ { split($0, q, "\""); name[$1] = q[2]; next }
        /^func AllComponents\(/ { mode = "all" }
        /^func \(c Component\) Volume\(/ { mode = "volume" }
        /^func \(c Component\) Description\(/ { mode = "text" }
        /^func ConfigFiles\(/ { config = quoted($0) }
        /^func ReferenceFiles\(/ { reference = quoted($0) }
        /^}/ { mode = "" }
        mode == "all" && /^\t\tComponent/ { sub(/,$/, "", $1); order[++n] = $1 }
        /^\tcase Component/ { current = $2; sub(/:$/, "", current) }
        /^\tdefault:/ { current = "" }
        mode == "volume" && /return "/ { split($0, q, "\""); volume[current] = q[2] }
        mode == "text" && /return "/ && current != "ComponentConfig" { split($0, q, "\""); text[current] = q[2] }
        END {
            for (i = 1; i <= n; i++)
                printf "component %s|%s|%s\n", name[order[i]], volume[order[i]], text[order[i]]
            print "config" config
            print "reference" reference
        }' "$go_file")" || fail "cannot read $go_file" || return 1
    shell_lists="$(
        # shellcheck source=lib/netmon-stack.sh
        source "$SCRIPTS_DIR/lib/netmon-stack.sh"
        for c in "${NETMON_COMPONENTS[@]}"; do
            text="$(component_description "$c")"
            [ "$c" = config ] && text=""
            printf 'component %s|%s|%s\n' "$c" "$(component_volume "$c")" "$text"
        done
        printf 'config %s\n' "${NETMON_CONFIG_FILES[*]}"
        printf 'reference %s\n' "${NETMON_REFERENCE_FILES[*]}"
    )"
    # The volume and the text of a known component show that the Go file was read.
    assert_contains "reads the Go lists" "$go_lists" "component grafana|grafana-data|Grafana database" || return 1
    assert_eq "component and file lists" "$shell_lists" "$go_lists"
}

# A guard is not a guard until it has been seen to refuse. This is the meta
# test for assert_contains's empty-needle check: the helper every other
# assertion in this file is built on.
test_assert_contains_refuses_an_empty_needle() {
    local out
    if out="$(assert_contains "meta" "any haystack at all" "" 2>&1)"; then
        fail "assert_contains accepted an empty needle" || return 1
    fi
    case "$out" in
    *"empty needle"*) : ;;
    *) fail "the refusal did not explain itself: $out" || return 1 ;;
    esac
    # Positive control: the same helper still accepts a real needle, so the
    # refusal above is the guard firing and not the helper being broken.
    assert_contains "a real needle still matches" "any haystack at all" "haystack" || return 1
}

# The sought member is archived first, with a listing larger than a pipe buffer.
test_archive_assertions_hold_on_a_large_archive() {
    local src="$TEST_TMP/large" archive="$TEST_TMP/large.tar.gz" i
    mkdir -p "$src/fill"
    printf 'FIRST MODULE\n' >"$src/FIRST-MIB.txt"
    for ((i = 1; i <= 1500; i++)); do
        : >"$src/fill/FILLER-$i-MIB.txt"
    done
    tar -C "$src" -czf "$archive" ./FIRST-MIB.txt ./fill || fail "could not build the fixture" || return 1

    assert_archive_has_member "first of 1500 members" "$archive" 'FIRST-MIB.txt' || return 1
    assert_archive_has_member "last of 1500 members" "$archive" 'FILLER-1500-MIB.txt' || return 1
    assert_archive_member_holds "first member's content" "$archive" ./FIRST-MIB.txt 'FIRST MODULE' || return 1
    # Negative control: an absent member is still refused, so the passes above
    # are the member being found and not the helper accepting everything.
    if assert_archive_has_member "absent" "$archive" 'ABSENT-MIB.txt' 2>/dev/null; then
        fail "assert_archive_has_member accepted an absent member" || return 1
    fi
}

# lint-early-exit-pipes.sh is what keeps "producer | grep -q" out of pipefail
# scripts (make lint-scripts). It must name a planted site by file and line.
test_lint_early_exit_pipes_catches_a_planted_site() {
    # The pipe is spliced in from $p so this file does not plant the sites in
    # itself: make lint-scripts scans it too.
    local f="$TEST_TMP/planted.sh" p='|' out
    printf '%s\n' '#!/bin/bash' 'set -euo pipefail' 'x=1' \
        "if strings -a bin $p grep -q marker; then :; fi" \
        "tar -tzf a.tgz $p" '    grep -Eqx member' \
        "v=\"\$(find . -name x $p head -1)\"" >"$f"
    if out="$("$LINT_PIPES" "$f" 2>&1)"; then
        fail "the lint passed a file with three planted sites" || return 1
    fi
    assert_contains "names the one-line grep -q" "$out" "$f:4:" || return 1
    assert_contains "names the split pipe's consumer" "$out" "$f:6:" || return 1
    assert_contains "names the head" "$out" "$f:7:" || return 1
}

test_lint_early_exit_pipes_passes_a_clean_file() {
    local f="$TEST_TMP/clean.sh" plain="$TEST_TMP/plain.sh" p='|' out
    # shellcheck disable=SC2016 # the lines are script text, written unexpanded
    printf '%s\n' '#!/bin/bash' 'set -uo pipefail' \
        "# a comment may say: strings bin $p grep -q marker" \
        'grep -q marker bin' \
        'out="$(tar -tzf a.tgz)"; grep -q member <<<"$out"' \
        "[ \"\$(strings bin $p grep -c marker)\" -gt 0 ]" \
        'a || grep -q x file' \
        "printf one $p grep -qx one # pipefail-ok: one short write" >"$f"
    out="$("$LINT_PIPES" "$f" 2>&1)" || fail "the lint refused a clean file: $out" || return 1
    # Without pipefail the pipeline's status is grep's, so the shape is safe.
    printf '%s\n' '#!/bin/bash' 'set -e' "strings bin $p grep -q marker" >"$plain"
    out="$("$LINT_PIPES" "$plain" 2>&1)" || fail "the lint refused a file without pipefail: $out" || return 1
    # A marker with no reason is not an allowance.
    printf '%s\n' 'set -o pipefail' "printf x $p grep -q x # pipefail-ok:" >"$plain"
    if "$LINT_PIPES" "$plain" >/dev/null 2>&1; then
        fail "the lint accepted a marker that gives no reason" || return 1
    fi
}

# docker_prune_sites prints file:line of each command in the given files that
# prunes Docker data, with the line the command starts on. A command split with
# backslashes is read as one, quotes and commas count as blanks, and a line that
# is only a comment is ignored. In a YAML file the lines of a folded block (>),
# of a plain or quoted value and of a [list] are joined as YAML joins them; a
# literal block (|) keeps its lines. CRLF line ends are read as LF. Not read: a
# list with one "- word" item per line, a value put together from anchors or
# variables, and the escapes of a double-quoted value other than the one of its
# line end.
docker_prune_sites() {
    awk '
        # buf holds the shell line read so far, back to the first of the lines
        # that backslashes join; off and at map its columns to lines of the file.
        function check(    cmd, p, i) {
            cmd = buf
            gsub(/["\047,]/, " ", cmd)
            if (match(cmd, /(docker|DOCKER|podman)[^|;&]*[ \t]prune([^A-Za-z0-9_-]|$)/) ||
                match(cmd, /(^|[^A-Za-z0-9_-])(image|volume|network|container|builder|buildx|system)([ \t]+-[^ \t]+)*[ \t]+prune([^A-Za-z0-9_-]|$)/)) {
                p = RSTART
                if (substr(cmd, p, 1) ~ /[|;&]/) p++
                while (p > 1 && substr(cmd, p - 1, 1) !~ /[|;&]/) p--
                while (substr(cmd, p, 1) ~ /[ \t]/) p++
                for (i = n; i > 1 && off[i] > p; i--);
                print file ":" at[i]
            }
            buf = ""; n = linen = linestart = 0
        }
        function add(text) { off[++n] = length(buf) + 1; at[n] = FNR; buf = buf text }
        # endline ends a line of the shell text.
        function endline() {
            open = 0
            if (substr(buf, linestart + 1) ~ /^[ \t]*#/) {
                buf = substr(buf, 1, linestart); n = linen
            } else if (sub(/\\$/, " ", buf)) {
                linestart = length(buf); linen = n
            } else check()
        }
        function finish() { if (open) endline(); if (buf != "") check(); mode = ""; glue = 0 }
        # fold adds a line that YAML joins to the one before it; an empty line
        # stands for a line end.
        function fold(text) {
            if (text ~ /^[ \t]*$/) {
                if (!open) add("")
                endline()
                return
            }
            if (open && !glue) buf = buf " "
            glue = 0
            add(text); open = 1
        }
        # quoted adds a line of a quoted value and ends the value at its quote.
        function quoted(text, rest,    done) {
            if (quote == "\"") {
                done = rest ~ /^([^"\\]|\\.)*"/
                if (!done && match(rest, /\\+$/) && RLENGTH % 2) {
                    fold(substr(text, 1, length(text) - 1)); glue = 1
                    return
                }
            } else {
                gsub(/\047\047/, "", rest)
                done = index(rest, "\047")
            }
            fold(text)
            if (done) finish()
        }
        # entry reads a line outside of any value; parent is the column that the
        # further lines of its value are indented beyond.
        function entry(s, col,    key) {
            if (!pending || col <= parent) parent = col
            while (match(s, /^-([ \t]+|$)/)) {
                parent = col; col += RLENGTH; s = substr(s, RLENGTH + 1)
            }
            if (s ~ /^["\047]/) key = match(s, /^("[^"]*"|\047[^\047]*\047)[ \t]*:([ \t]+|$)/)
            else key = s !~ /^[[{]/ && match(s, /:([ \t]+|$)/) && substr(s, 1, RSTART) !~ /[ \t]#/
            if (key) { parent = col; s = substr(s, RSTART + RLENGTH) }
            while (match(s, /^[&!][^ \t]*([ \t]+|$)/)) s = substr(s, RLENGTH + 1)
            pending = s ~ /^(#.*)?$/
            if (pending) return
            if (s ~ /^[|>]([-+]?[1-9]?|[1-9][-+]?)([ \t]+#.*)?[ \t]*$/) {
                mode = substr(s, 1, 1)
                sub(/#.*/, "", s)
                width = match(s, /[1-9]/) ? parent + substr(s, RSTART, 1) : -1
            } else if (s ~ /^["\047]/) {
                mode = "quoted"; quote = substr(s, 1, 1)
                quoted(s, substr(s, 2))
            } else {
                mode = "plain"
                if (s !~ /^[[{]/) sub(/[ \t]#.*/, "", s)
                fold(s)
            }
        }
        FNR == 1 { finish(); pending = 0; file = FILENAME; yaml = file ~ /\.ya?ml$/ }
        { sub(/\r$/, "") }
        !yaml { add($0); endline(); next }
        {
            blank = $0 ~ /^[ \t]*$/
            match($0, /^ */); indent = RLENGTH
            text = $0; sub(/^[ \t]+/, "", text)
        }
        mode == "|" || mode == ">" {
            if (width < 0 && !blank && indent > parent) width = indent
            if (blank || (width >= 0 && indent >= width)) {
                if (!blank) text = substr($0, width + 1)
                if (mode == "|") { add(text); endline() }
                else if (text ~ /^[ \t]/) {
                    if (open) endline()
                    add(text); endline()
                } else fold(text)
                next
            }
            finish()
        }
        mode == "quoted" { quoted(text, text); next }
        text ~ /^#/ { next }
        mode == "plain" && (blank || indent > parent) {
            if (text !~ /^[[{]/) sub(/[ \t]#.*/, "", text)
            fold(text)
            next
        }
        blank { next }
        { finish(); entry(text, indent) }
        END { finish() }' "$@"
}

# The daemon is shared with other jobs and with deployed stacks, so no make
# target, workflow or script may prune it.
test_no_ci_path_prunes_docker() {
    local root="$SCRIPTS_DIR/.." files sites
    mapfile -t files < <(cd "$root" && git ls-files \
        'Makefile' '*/Makefile' '*.mk' '.github/*.yml' '.github/*.yaml' '*.sh' 'scripts/tests/fake-docker')
    # The list reached each kind of file.
    assert_contains "scans the Makefile" " ${files[*]} " " Makefile " || return 1
    assert_contains "scans the workflows" " ${files[*]} " " .github/workflows/ci.yml " || return 1
    assert_contains "scans the scripts" " ${files[*]} " " scripts/deploy.sh " || return 1
    assert_contains "scans the integration scripts" " ${files[*]} " " test/integration/run-tests.sh " || return 1

    sites="$(cd "$root" && docker_prune_sites "${files[@]}")" || fail "the scan failed" || return 1
    [ -z "$sites" ] || fail "these commands prune Docker: $sites" || return 1
}

# crlf_file gives every line of the file $1 a CRLF line end.
crlf_file() {
    if ! awk '{ printf "%s\r\n", $0 }' "$1" >"$1.crlf" || ! mv "$1.crlf" "$1"; then
        fail "cannot give $1 CRLF line ends"
        return 1
    fi
}

test_a_planted_docker_prune_is_found() {
    # The word is spliced in from $p so this file does not hold the commands.
    local p=prune src f cmd lines sites
    for src in Makefile .github/workflows/ci.yml scripts/deploy.sh; do
        f="$TEST_TMP/$(basename "$src")"
        # shellcheck disable=SC2016 # the commands are script text, written unexpanded
        for cmd in "docker image $p -af" "docker volume $p -f" "docker network $p -f" \
            "docker container $p -f" "docker builder $p -af" "docker buildx --builder x $p -f" \
            "docker system $p --volumes" "docker --context ci system $p -f" \
            '$(DOCKER) system '"$p" '"$cli" volume '"$p" "[\"docker\", \"system\", \"$p\"]" \
            $'docker system \\\n        '"$p -f"; do
            cp "$SCRIPTS_DIR/../$src" "$f" || fail "cannot copy $src" || return 1
            lines="$(wc -l <"$f")"
            printf '\t%s\n' "$cmd" >>"$f"
            sites="$(docker_prune_sites "$f")"
            assert_eq "$src with: $cmd" "$sites" "$f:$((lines + 1))" || return 1
            crlf_file "$f" || return 1
            assert_eq "$src with CRLF line ends and: $cmd" "$(docker_prune_sites "$f")" "$sites" || return 1
        done
    done
}

test_other_prunes_are_not_docker_prunes() {
    local f="$TEST_TMP/clean.sh" p=prune
    printf '%s\n' "# never run docker system $p here" \
        "find . -path ./docker/log -$p -o -type f -print" \
        "git worktree $p" 'docker volume rm -f one' >"$f"
    assert_eq "a file that prunes no Docker data" "$(docker_prune_sites "$f")" ""
}

# planted_step writes a workflow to $TEST_TMP/step.yml whose step, from line 5
# on, is made of the arguments, and fails unless the scan reports exactly the
# lines in $1 for it, with LF and with CRLF line ends. PRUNE in an argument
# stands for the word itself.
planted_step() {
    local want="$1" f="$TEST_TMP/step.yml" p=prune eol
    shift
    {
        printf '%s\n' 'jobs:' '  a:' '    runs-on: x' '    steps:'
        printf '%s\n' "${@//PRUNE/$p}"
        printf '%s\n' '      - name: git worktree' "        run: git worktree $p"
    } >"$f"
    for eol in LF CRLF; do
        [ "$eol" = LF ] || crlf_file "$f" || return 1
        assert_eq "the lines reported with $eol line ends for: $*" \
            "$(docker_prune_sites "$f" | while IFS= read -r site; do printf '%s ' "${site##*:}"; done)" \
            "${want:+$want }" || return 1
    done
}

# shellcheck disable=SC1003 # the backslashes end lines of the workflow
test_a_docker_prune_split_over_yaml_lines_is_found() {
    local style
    for style in '>' '>-' '>+' '>2-' '>-2' '!!str >- # why'; do
        planted_step 6 "      - run: $style" '          docker system' '          PRUNE -f' || return 1
    done
    # The line is the one of the command, not of the block.
    planted_step 8 '      - name: x' '        run: >-' '          echo one &&' \
        '          docker system' '          PRUNE -f' || return 1
    planted_step 7 '      - run: >-' '' '          docker' '          system' '          PRUNE' || return 1
    # A more indented line keeps its newline, which a backslash still escapes.
    planted_step 6 '      - run: >-' '          docker system \' '            PRUNE -f' || return 1
    planted_step 6 '      - run: |' '          docker system \' '            PRUNE -f' || return 1
    planted_step 7 '      - run:' '          >-' '          docker system' '          PRUNE -f' || return 1
    # Plain and quoted values fold as well.
    planted_step 5 '      - run: docker system' '          PRUNE -f' || return 1
    planted_step 6 '      - run:' '          docker system' '            PRUNE -f' || return 1
    planted_step 5 '      - run: "docker system' '          PRUNE -f"' || return 1
    planted_step 5 '      - run: "docker sys\' '          tem PRUNE -f"' || return 1
    planted_step 5 "      - run: 'docker system" "          PRUNE -f'" || return 1
    planted_step 5 '      - run: ["docker",' '          "system", "PRUNE"]' || return 1
    # What follows a block is read again.
    planted_step '6 8' '      - run: |' '          docker system PRUNE' \
        '      - run: >-' '          docker volume' '          PRUNE' || return 1
}

test_separate_yaml_lines_are_not_joined_into_a_docker_prune() {
    planted_step '' '      - run: |' '          docker system' '          PRUNE -f' || return 1
    planted_step '' '      - run: |-' '          docker info' '          git worktree PRUNE' || return 1
    planted_step '' '      - run: >-' '          docker info' '' '          git worktree PRUNE' || return 1
    planted_step '' '      - run: >-' '          docker info' '            git worktree PRUNE' || return 1
    planted_step '' '      - run: >-' '          docker info;' '          git worktree PRUNE' || return 1
    planted_step '' '      - run: >-' '          # never run docker system' '          PRUNE -f' || return 1
    planted_step '' '      - run: docker info' '' '          git worktree PRUNE' || return 1
    planted_step '' '      - run: "docker info' '' '          git worktree PRUNE"' || return 1
    planted_step '' '      - run: docker info' '      - run: git worktree PRUNE' || return 1
    planted_step '' '      - name: docker' '        run: git worktree PRUNE' || return 1
}

# run_integration_runner runs the integration suite's runner against a stub
# docker that logs its calls to $TEST_TMP/calls and fails the command $1.
run_integration_runner() {
    local bin="$TEST_TMP/runner-bin"
    mkdir -p "$bin"
    printf '%s\n' '#!/usr/bin/env bash' "printf '%s\\n' \"\$*\" >>\"$TEST_TMP/calls\"" \
        "case \"\$*\" in *\"$1\"*) exit 1 ;; esac" >"$bin/docker"
    chmod +x "$bin/docker"
    : >"$TEST_TMP/calls"
    env PATH="$bin:$PATH" "$SCRIPTS_DIR/../test/integration/run-tests.sh" >"$TEST_TMP/runner.log" 2>&1
}

# The runner tells the tests that the sibling daemon is required, most of all
# when it could not start one: the backup tests then fail instead of skipping.
test_the_integration_runner_requires_the_sibling_daemon() {
    local broken run
    for broken in 'no such call' 'up -d --wait dind' 'save '; do
        run_integration_runner "$broken" || fail "the runner failed with '$broken' broken" || return 1
        run="$(grep -E -- 'run --rm --build' "$TEST_TMP/calls")"
        assert_contains "with '$broken' broken" "$run" "-e NETMON_REQUIRE_DIND=1" || return 1
        case "$broken:$run" in
        'no such call:'*DOCKER_HOST=*) ;;
        'no such call:'*) fail "a running daemon was not offered: $run" || return 1 ;;
        *DOCKER_HOST=*) fail "an unusable daemon was offered: $run" || return 1 ;;
        esac
    done
}

# --- runner ---------------------------------------------------------------

run_test() {
    local name="$1"
    printf '  %-58s' "$name"
    new_fixture
    if (
        set +e
        "$name"
    ); then
        printf 'PASS\n'
        PASS=$((PASS + 1))
    else
        printf 'FAIL\n'
        FAIL=$((FAIL + 1))
        FAILED_TESTS+=("$name")
    fi
    drop_fixture
}

main() {
    local filter="${1:-}" name
    command -v jq >/dev/null 2>&1 || {
        printf 'jq is required to run these tests\n' >&2
        exit 1
    }
    [ -x "$FAKE_DOCKER" ] || chmod +x "$FAKE_DOCKER"

    printf 'backup/restore script tests\n\n'
    while read -r name; do
        [ -n "$filter" ] && case "$name" in *"$filter"*) ;; *) continue ;; esac
        run_test "$name"
    done < <(declare -F | awk '{print $3}' | grep '^test_' | sort)

    printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
    if [ "$FAIL" -gt 0 ]; then
        printf 'failed: %s\n' "${FAILED_TESTS[*]}"
        exit 1
    fi
}

main "$@"
