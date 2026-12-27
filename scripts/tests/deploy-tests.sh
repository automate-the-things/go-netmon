#!/usr/bin/env bash
# Usage: deploy-tests.sh [test-name-substring] -- tests deploy.sh, install.sh and migrate.sh against a stub ssh; no host is contacted.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/../.." && pwd)"
REAL_INSTALL="$(command -v install)"

PASS=0
FAIL=0
FAILED_TESTS=()

# Set by setup for each test.
WORK=""
OUT=""
RC=0

# --- assertions -------------------------------------------------------------

fail() {
    printf '    FAIL: %s\n--- output (exit %s) ---\n%s\n--------------\n' "$*" "$RC" "$OUT" >&2
    return 1
}

assert_rc() { [ "$RC" -eq "$1" ] || fail "expected exit $1, got $RC"; }

assert_failed() { [ "$RC" -ne 0 ] || fail "expected a non-zero exit"; }

assert_output() {
    case "$OUT" in
        *"$1"*) ;;
        *) fail "output did not contain '$1'" ;;
    esac
}

refute_output() {
    case "$OUT" in
        *"$1"*) fail "output contains '$1'" ;;
    esac
}

# calls prints what the stubs recorded, one command per line.
calls() { cat "$WORK/calls"; }

assert_called() {
    case "$(calls)" in
        *"$1"*) ;;
        *) fail "'$1' was never run; calls: $(calls)" ;;
    esac
}

refute_called() {
    case "$(calls)" in
        *"$1"*) fail "'$1' was run; calls: $(calls)" ;;
    esac
}

assert_content() {
    [ "$(cat "$1" 2>/dev/null)" = "$2" ] || fail "$1 does not hold '$2'"
}

assert_empty_dir() {
    [ -z "$(ls -A "$1")" ] || fail "$1 is not empty: $(ls -A "$1")"
}

# --- stubs ------------------------------------------------------------------

stub() {
    cat >"$WORK/stubs/${1:?}"
    chmod +x "$WORK/stubs/$1"
}

# setup makes a fresh work directory: root/ stands for the target's file system.
setup() {
    WORK="$TMPDIR_TEST/${1:?}"
    mkdir -p "$WORK/stubs" "$WORK/local-tmp" "$WORK/root/tmp" \
        "$WORK/root/var/lib/go-netmon"
    : >"$WORK/calls"

    # ssh runs the remote command here, with /var/lib and mktemp moved under
    # root/. FAIL_REMOTE fails the commands that contain it. The installer is
    # recorded and not run: it writes to /usr and /etc.
    stub ssh <<'EOF'
#!/usr/bin/env bash
shift
cmd="$*"
printf 'ssh %s\n' "$cmd" >>"$WORK/calls"
if [[ -n "${FAIL_REMOTE:-}" && "$cmd" == *"$FAIL_REMOTE"* ]]; then
    cat >/dev/null
    echo "stub: remote command failed" >&2
    exit 1
fi
case "$cmd" in
    'mktemp -d /tmp/'*) cmd="mktemp -d '$WORK/root/tmp/${cmd##*/}'" ;;
    *"/install.sh'"*)
        staged="${cmd##*bash \'}"
        staged="${staged%/install.sh\'*}"
        (cd "$staged" && find . -type f | sort) >"$WORK/payload"
        exit 0
        ;;
esac
bash -c "${cmd//\/var\/lib\//$WORK/root/var/lib/}"
EOF

    stub sudo <<'EOF'
#!/usr/bin/env bash
[[ "$1" == -n ]] && shift
exec "$@"
EOF

    stub systemctl <<'EOF'
#!/usr/bin/env bash
printf 'systemctl %s\n' "$*" >>"$WORK/calls"
case "$1" in
    is-active) [[ "${!#}" != "${INACTIVE_UNIT:-}" ]] || exit 3 ;;
    enable)
        if [[ "$2" == "${ENABLE_FAILS:-}" ]]; then
            echo "Failed to enable unit: stub refusal" >&2
            exit 1
        fi
        ;;
esac
EOF

    # Prometheus readiness and the web UI's status code.
    stub curl <<'EOF'
#!/usr/bin/env bash
printf 'curl %s\n' "${!#}" >>"$WORK/calls"
case "${!#}" in
    *:9090/-/ready) exit "${PROM_READY_RC:-0}" ;;
    *) printf '%s' "${WEBUI_CODE:-200}" ;;
esac
EOF

    # Ownership needs root and accounts this machine does not have.
    stub install <<'EOF'
#!/usr/bin/env bash
args=()
while [[ $# -gt 0 ]]; do
    case "$1" in
        -o|-g) shift 2 ;;
        *) args+=("$1"); shift ;;
    esac
done
exec "$REAL_INSTALL" "${args[@]}"
EOF
    stub journalctl <<<$'#!/usr/bin/env bash\necho "journal of $2"'
    stub uname <<<$'#!/usr/bin/env bash\necho x86_64'
    local quiet
    for quiet in chown id sleep useradd; do
        stub "$quiet" <<<$'#!/usr/bin/env bash\nexit 0'
    done
}

# run runs "[VAR=value...] command..." with the stubs first on PATH and nothing
# else from the caller's environment.
run() {
    RC=0
    OUT="$(env -i PATH="$WORK/stubs:$PATH" HOME="$WORK" TMPDIR="$WORK/local-tmp" \
        USER=ops WORK="$WORK" REAL_INSTALL="$REAL_INSTALL" "$@" 2>&1 </dev/null)" || RC=$?
}

# --- deploy.sh --------------------------------------------------------------

# make_repo builds a tree with deploy.sh, the real deploy/ and stand-in binaries.
make_repo() {
    local b
    mkdir -p "$WORK/repo/scripts" "$WORK/repo/bin" "$WORK/repo/dist" "$WORK/repo/mibs/standard"
    cp "$REPO_DIR/scripts/deploy.sh" "$WORK/repo/scripts/deploy.sh"
    cp -a "$REPO_DIR/scripts/lib" "$WORK/repo/scripts/lib"
    cp -a "$REPO_DIR/deploy" "$WORK/repo/deploy"
    echo mib >"$WORK/repo/mibs/standard/TEST-MIB"
    for b in bin/go-netmon bin/go-netmon-webui bin/netmon bin/netmon-backup bin/mib-importer dist/prometheus; do
        echo "$b" >"$WORK/repo/$b"
    done
}

# deploy_with runs deploy.sh with the given variables, the web UI wait cut to 1 s.
deploy_with() {
    make_repo
    run WEBUI_READY_TIMEOUT=1 "$@" "$WORK/repo/scripts/deploy.sh" \
        --host appliance.invalid --with-prometheus --skip-build
}

test_deploy_ships_the_units_and_checks_each_one() {
    deploy_with || return 1
    assert_rc 0 || return 1
    local u payload
    payload="$(cat "$WORK/payload")"
    for u in go-netmon.service go-netmon-webui.service prometheus.service; do
        [[ $'\n'"$payload"$'\n' == *$'\n'"./$u"$'\n'* ]] || fail "$u was not shipped: $payload" || return 1
        assert_called "systemctl is-active --quiet $u" || return 1
        assert_output "$u active" || return 1
    done
    assert_output "Deployed" || return 1
    assert_empty_dir "$WORK/root/tmp" || return 1
    assert_empty_dir "$WORK/local-tmp"
}

test_deploy_fails_when_a_unit_is_not_active() {
    local u
    for u in go-netmon.service go-netmon-webui.service prometheus.service; do
        setup "inactive-$u"
        deploy_with INACTIVE_UNIT="$u"
        assert_failed || return 1
        assert_output "$u NOT active" || return 1
        assert_output "journal of $u" || return 1
        refute_output "Deployed" || return 1
    done
}

test_deploy_fails_when_the_web_ui_does_not_answer() {
    deploy_with WEBUI_CODE=000
    assert_failed || return 1
    assert_output "did not answer 200" || return 1
    assert_output "journal of go-netmon-webui.service" || return 1
    refute_output "Deployed"
}

test_deploy_dry_run_runs_no_remote_command() {
    deploy_with DRY_RUN=1
    assert_rc 0 || return 1
    [ ! -s "$WORK/calls" ] || fail "commands were run: $(calls)" || return 1
    assert_empty_dir "$WORK/local-tmp"
}

test_deploy_removes_the_remote_staging_directory_when_a_step_fails() {
    local step
    for step in /install.sh "tar -C"; do
        setup "staging-${step//[^a-z]/}"
        deploy_with FAIL_REMOTE="$step"
        assert_failed || return 1
        assert_called "mktemp -d" || return 1
        assert_empty_dir "$WORK/root/tmp" || return 1
        assert_empty_dir "$WORK/local-tmp" || return 1
        refute_called "is-active" || return 1
    done
}

# --- options deploy.sh and migrate.sh share ---------------------------------

test_shared_options_mean_the_same_in_both_scripts() {
    local script
    make_backup poller webui metrics
    for script in deploy.sh migrate.sh; do
        local cmd=("$REPO_DIR/scripts/$script")
        run "${cmd[@]}" --help
        assert_rc 0 || return 1
        assert_output "Usage: $script" || return 1

        run "${cmd[@]}" --host appliance.invalid --bogus
        assert_rc 2 || return 1
        assert_output "unknown option: --bogus" || return 1
        assert_output "Usage: $script" || return 1

        run "${cmd[@]}" --dry-run
        assert_rc 2 || return 1
        assert_output "--host is required" || return 1

        run "${cmd[@]}" --host
        assert_failed || return 1
    done
    run "$REPO_DIR/scripts/migrate.sh" --host appliance.invalid
    assert_rc 2 || return 1
    assert_output "--backup is required" || return 1
    [ ! -s "$WORK/calls" ] || fail "commands were run: $(calls)"
}

test_shared_options_reach_ssh() {
    # Prints its arguments, so that the options and the target can be read.
    stub ssh <<'EOF'
#!/usr/bin/env bash
printf '<%s>' "$@" >>"$WORK/calls"
exit 1
EOF
    make_repo
    run SSH_OPTS="-p 2222" "$WORK/repo/scripts/deploy.sh" \
        --skip-build --user admin --host appliance.invalid
    assert_failed || return 1
    assert_called "<-p><2222><admin@appliance.invalid><true>" || return 1

    : >"$WORK/calls"
    make_backup poller webui metrics
    run SSH_OPTS="-p 2222" HOST=other.invalid "$REPO_DIR/scripts/migrate.sh" \
        --backup "$WORK/backup" --user admin --host appliance.invalid --dry-run
    assert_rc 0 || return 1
    assert_output "DRY RUN" || return 1
    assert_called "<-p><2222><admin@appliance.invalid><sudo" || return 1

    : >"$WORK/calls"
    run HOST=other.invalid "$REPO_DIR/scripts/migrate.sh" --backup "$WORK/backup" --dry-run
    assert_rc 0 || return 1
    assert_called "<ops@other.invalid><sudo"
}

test_deploy_dry_run_option_runs_no_remote_command() {
    make_repo
    run "$WORK/repo/scripts/deploy.sh" --host appliance.invalid --with-prometheus --dry-run
    assert_rc 0 || return 1
    assert_output "DRY RUN" || return 1
    [ ! -s "$WORK/calls" ] || fail "commands were run: $(calls)"
}

test_deploy_no_start_tells_the_installer_not_to_start() {
    deploy_with
    assert_rc 0 || return 1
    assert_called "START_SERVICES='1'" || return 1

    : >"$WORK/calls"
    run "$WORK/repo/scripts/deploy.sh" --host appliance.invalid --skip-build --no-start
    assert_rc 0 || return 1
    assert_called "START_SERVICES=''" || return 1
    refute_called "is-active"
}

# --- unit files -------------------------------------------------------------

test_web_ui_unit_is_type_notify_and_the_poller_waits_for_it() {
    grep -qx 'Type=notify' "$REPO_DIR/deploy/go-netmon-webui.service" \
        || fail "the web UI unit is not Type=notify" || return 1
    grep -q '^After=.*go-netmon-webui\.service' "$REPO_DIR/deploy/go-netmon.service" \
        || fail "the poller unit is not ordered after the web UI"
}

# --- install.sh -------------------------------------------------------------

# make_payload lays out what deploy.sh ships. The root check is taken out of
# the copy, so the test runs as any user and writes only under $WORK.
make_payload() {
    local text check="\$EUID -ne 0"
    mkdir -p "$WORK/payload.d/bin" "$WORK/payload.d/mibs/standard" "$WORK/usr/bin" "$WORK/units"
    cp -a "$REPO_DIR/deploy/." "$WORK/payload.d/"
    echo poller >"$WORK/payload.d/bin/go-netmon"
    echo mib >"$WORK/payload.d/mibs/standard/TEST-MIB"
    text="$(cat "$REPO_DIR/deploy/install.sh")"
    [[ "$text" == *"$check"* ]] || fail "install.sh has no root check to replace" || return 1
    printf '%s\n' "${text/"$check"/0 -ne 0}" >"$WORK/payload.d/install.sh"
}

# install_with runs the installer with every directory under $WORK.
install_with() {
    run BIN_DIR="$WORK/usr/bin" CONF_DIR="$WORK/etc" DATA_DIR="$WORK/data" \
        PROM_DATA_DIR="$WORK/prom" SHARE_DIR="$WORK/share" UNIT_DIR="$WORK/units" \
        WITH_PROMETHEUS=1 "$@" bash "$WORK/payload.d/install.sh"
}

test_install_installs_enables_and_starts_the_units() {
    make_payload || return 1
    install_with
    assert_rc 0 || return 1
    local u
    for u in go-netmon.service go-netmon-webui.service prometheus.service; do
        cmp -s "$REPO_DIR/deploy/$u" "$WORK/units/$u" || fail "$u was not installed" || return 1
        assert_called "systemctl enable $u" || return 1
        assert_called "systemctl restart $u" || return 1
    done
    # The poller reads its devices from the web UI, so it starts last.
    case "$(calls)" in
        *"restart go-netmon-webui.service"*"restart go-netmon.service"*) ;;
        *) fail "the poller was not started after the web UI: $(calls)" ;;
    esac
}

test_install_keeps_configuration_and_unchanged_units() {
    make_payload || return 1
    install_with
    assert_rc 0 || return 1
    echo mine >"$WORK/etc/config.yaml"
    : >"$WORK/calls"
    install_with
    assert_rc 0 || return 1
    assert_content "$WORK/etc/config.yaml" mine || return 1
    refute_called "daemon-reload" || return 1

    install_with FORCE_CONFIG=1
    assert_rc 0 || return 1
    cmp -s "$REPO_DIR/deploy/config.yaml" "$WORK/etc/config.yaml" \
        || fail "FORCE_CONFIG=1 did not replace config.yaml" || return 1
    local kept=("$WORK"/etc/config.yaml.replaced-*)
    assert_content "${kept[0]}" mine
}

test_install_names_the_unit_that_cannot_be_enabled() {
    make_payload || return 1
    install_with ENABLE_FAILS=go-netmon-webui.service
    assert_failed || return 1
    assert_output "Failed to enable unit: stub refusal" || return 1
    assert_output "cannot enable go-netmon-webui.service" || return 1
    refute_called "systemctl restart"
}

test_install_with_empty_start_services_starts_nothing() {
    make_payload || return 1
    install_with START_SERVICES=
    assert_rc 0 || return 1
    assert_called "systemctl enable go-netmon.service" || return 1
    assert_output "not started" || return 1
    refute_called "systemctl restart"
}

# --- migrate.sh -------------------------------------------------------------

# make_backup writes a backup of the given components in netmon-backup's layout.
make_backup() {
    local c
    mkdir -p "$WORK/backup/volumes"
    for c in "$@"; do
        mkdir -p "$WORK/src/$c"
        echo "new $c" >"$WORK/src/$c/data"
        tar -C "$WORK/src/$c" -czf "$WORK/backup/volumes/$c.tar.gz" .
    done
    echo '{}' >"$WORK/backup/manifest.json"
    (cd "$WORK/backup" && find . -type f -exec sha256sum {} +) >"$WORK/checksums"
    mv -- "${WORK:?}/checksums" "${WORK:?}/backup/checksums.sha256"
}

# populate_target gives every destination old data.
populate_target() {
    local d
    for d in go-netmon/poller go-netmon/webui prometheus; do
        mkdir -p "$WORK/root/var/lib/$d"
        echo old >"$WORK/root/var/lib/$d/data"
    done
}

# snapshot prints names, modes, times and contents below a directory.
snapshot() {
    (cd "$1" && find . -printf '%p %m %T@\n' | sort && find . -type f -exec sha256sum {} + | sort)
}

migrate_with() {
    run "$@" "$REPO_DIR/scripts/migrate.sh" --host appliance.invalid --backup "$WORK/backup"
}

# assert_target_untouched: the services were not stopped and no data was moved.
assert_target_untouched() {
    refute_called "systemctl stop" || return 1
    refute_called "sudo mv" || return 1
    local d
    for d in go-netmon/poller go-netmon/webui prometheus; do
        assert_content "$WORK/root/var/lib/$d/data" old || return 1
        [ ! -e "$WORK/root/var/lib/$d.replaced" ] || fail "$d was moved aside" || return 1
    done
}

test_migrate_restores_every_component_and_leaves_the_backup_alone() {
    local before c dest
    make_backup poller webui metrics
    populate_target
    before="$(snapshot "$WORK/backup")"
    migrate_with REPLACE=1
    assert_rc 0 || return 1
    assert_output "Migrated" || return 1
    for c in poller:go-netmon/poller webui:go-netmon/webui metrics:prometheus; do
        dest="$WORK/root/var/lib/${c#*:}"
        assert_content "$dest/data" "new ${c%%:*}" || return 1
        assert_content "$dest.replaced/data" old || return 1
    done
    assert_called "systemctl start" || return 1
    [ "$(snapshot "$WORK/backup")" = "$before" ] || fail "the uploaded backup directory changed" || return 1

    # Read in place on the target, the backup is not written either.
    migrate_with REPLACE=1 REMOTE_BACKUP=1
    assert_rc 0 || return 1
    [ "$(snapshot "$WORK/backup")" = "$before" ] || fail "the remote backup directory changed"
}

test_migrate_missing_part_stops_nothing() {
    local remote dry
    for remote in "" 1; do
        for dry in "" 1; do
            setup "missing-part-${remote:-0}${dry:-0}"
            make_backup poller webui
            populate_target
            migrate_with REPLACE=1 REMOTE_BACKUP="$remote" DRY_RUN="$dry"
            assert_failed || return 1
            assert_output "volumes/metrics.tar.gz missing from the backup" || return 1
            assert_target_untouched || return 1
        done
    done
}

test_migrate_keep_going_restores_what_is_there() {
    make_backup poller webui
    populate_target
    migrate_with REPLACE=1 KEEP_GOING=1
    assert_rc 0 || return 1
    assert_output "volumes/metrics.tar.gz absent, skipped" || return 1
    assert_content "$WORK/root/var/lib/go-netmon/webui/data" "new webui" || return 1
    assert_content "$WORK/root/var/lib/prometheus/data" old
}

test_migrate_refuses_a_corrupt_checksum() {
    local remote
    for remote in "" 1; do
        setup "corrupt-${remote:-0}"
        make_backup poller webui metrics
        populate_target
        echo damage >>"$WORK/backup/volumes/webui.tar.gz"
        migrate_with REPLACE=1 REMOTE_BACKUP="$remote"
        assert_failed || return 1
        assert_output "checksum verification FAILED" || return 1
        assert_target_untouched || return 1
    done
}

test_migrate_refuses_a_target_that_is_not_empty() {
    make_backup poller webui metrics
    populate_target
    migrate_with
    assert_failed || return 1
    assert_output "is not empty. Pass --replace" || return 1
    assert_target_untouched
}

test_migrate_dry_run_changes_nothing() {
    local before
    make_backup poller webui metrics
    populate_target
    before="$(snapshot "$WORK/root")"
    migrate_with REPLACE=1 DRY_RUN=1
    assert_rc 0 || return 1
    assert_output "Would stop services" || return 1
    refute_called "systemctl" || return 1
    [ "$(snapshot "$WORK/root")" = "$before" ] || fail "the target changed"
}

test_migrate_fails_when_a_unit_is_not_active() {
    local u
    for u in prometheus.service go-netmon-webui.service go-netmon.service; do
        setup "migrate-inactive-$u"
        make_backup poller webui metrics
        migrate_with INACTIVE_UNIT="$u"
        assert_failed || return 1
        assert_output "$u NOT active" || return 1
        refute_output "== Migrated" || return 1
    done
}

test_migrate_fails_when_prometheus_is_never_ready() {
    make_backup poller webui metrics
    migrate_with PROM_READY_RC=22
    assert_failed || return 1
    assert_output "prometheus NOT ready" || return 1
    refute_output "== Migrated"
}

test_migrate_restarts_services_when_a_restore_fails() {
    make_backup poller webui metrics
    populate_target
    migrate_with REPLACE=1 FAIL_REMOTE="-xzf"
    assert_failed || return 1
    assert_called "systemctl stop" || return 1
    assert_called "systemctl start" || return 1
    assert_content "$WORK/root/var/lib/go-netmon/poller/data" old
}

# --- runner -----------------------------------------------------------------

main() {
    local filter="${1:-}" t tests

    TMPDIR_TEST="$(mktemp -d)"
    trap 'rm -rf -- "${TMPDIR_TEST:?}"' EXIT INT TERM

    mapfile -t tests < <(compgen -A function test_ | sort)
    for t in "${tests[@]}"; do
        if [ -n "$filter" ] && [[ "$t" != *"$filter"* ]]; then
            continue
        fi
        printf '  %s\n' "$t"
        setup "$t"
        if "$t"; then
            PASS=$((PASS + 1))
        else
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$t")
        fi
    done

    printf '\ndeploy scripts: %d passed, %d failed\n' "$PASS" "$FAIL"
    if [ "$FAIL" -gt 0 ]; then
        printf 'failed:\n'
        printf '  %s\n' "${FAILED_TESTS[@]}"
        return 1
    fi
}

main "$@"
