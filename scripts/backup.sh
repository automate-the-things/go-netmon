#!/usr/bin/env bash
# Cold backup of a go-netmon stack: stops the compose services, archives every owned volume, the bind-mounted MIB tree and a web UI export, then restarts.

set -euo pipefail

netmon_prog="backup.sh"
# shellcheck source=lib/netmon-stack.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib/netmon-stack.sh"

usage() {
    cat <<'EOF'
Usage: backup.sh [options]

Creates a backup directory containing one compressed tar per Docker volume,
the bind-mounted repository configuration, the MIB source tree, a logical
export of the web UI's records, and a manifest describing all of it.

Options:
  -o, --output DIR    Parent directory for backups (default: <repo>/backups)
  -n, --name NAME     Backup directory name (default: netmon-<UTC timestamp>)
      --only LIST     Comma-separated components to back up
      --skip LIST     Comma-separated components to omit
      --no-logical    Skip the REST logical export
      --keep-stopped  Do not start the stack again afterwards
  -h, --help          Show this help

Exit status 3 means that the backup is complete, but the services could not be
started again.

EOF
    component_help
    cat <<'EOF'

Environment:
  NETMON_PROJECT       Compose project name (default: go-netmon)
  NETMON_WEBUI_URL     Web UI base URL for the logical export
  NETMON_HELPER_IMAGE  Image used to stream volume contents
  NETMON_MIB_TREE      Host MIB source directory (default: read from the
                       compose file's bind mount at /app/mibs)

The stack is stopped for the duration of the volume copy: files copied while
the services write to them can be inconsistent, so no hot backup is offered.
EOF
}

# --- arguments ------------------------------------------------------------

output_dir=""
backup_name=""
only_list=""
skip_list=""
do_logical=1
keep_stopped=0

while [ $# -gt 0 ]; do
    case "$1" in
    -o | --output)
        output_dir="${2:-}"
        shift 2
        ;;
    -n | --name)
        backup_name="${2:-}"
        shift 2
        ;;
    --only)
        only_list="${2:-}"
        shift 2
        ;;
    --skip)
        skip_list="${2:-}"
        shift 2
        ;;
    --no-logical)
        do_logical=0
        shift
        ;;
    --keep-stopped)
        keep_stopped=1
        shift
        ;;
    -h | --help)
        usage
        exit 0
        ;;
    *) die "unknown argument: $1 (try --help)" ;;
    esac
done

[ -n "$only_list" ] && [ -n "$skip_list" ] && die "--only and --skip are mutually exclusive"

output_dir="${output_dir:-$NETMON_REPO_ROOT/backups}"
timestamp="$(date -u +%Y%m%dT%H%M%SZ)"
backup_name="${backup_name:-netmon-$timestamp}"
backup_dir="$output_dir/$backup_name"

# --- component selection --------------------------------------------------

# shellcheck disable=SC2034  # skipped is filled only to check its names
requested=() skipped=() selected=()
read_component_list requested "$only_list"
read_component_list skipped "$skip_list"

if [ -n "$only_list" ]; then
    selected=("${requested[@]}")
else
    mapfile -t selected < <(filter_skipped "$skip_list" "${NETMON_COMPONENTS[@]}")
fi
[ "${#selected[@]}" -eq 0 ] && die "no components selected"

# --- preflight ------------------------------------------------------------

require_tools jq tar gzip sha256sum awk date
require_docker
[ -f "$NETMON_COMPOSE_FILE" ] || die "compose file not found: $NETMON_COMPOSE_FILE"

assert_project_ownership

[ -e "$backup_dir" ] && die "backup directory already exists: $backup_dir"

info "project:    $NETMON_PROJECT"
info "compose:    $NETMON_COMPOSE_FILE"
info "components: ${selected[*]}"
info "destination: $backup_dir"

# Resolve and prove ownership of every volume before creating output or stopping anything.
declare -a vol_components=() vol_docker=()
for c in "${selected[@]}"; do
    logical_vol="$(component_volume "$c")"
    [ -z "$logical_vol" ] && continue
    dvol="$(docker_volume_for "$logical_vol")"
    assert_volume_owned "$dvol"
    vol_components+=("$c")
    vol_docker+=("$dvol")
done

report_unmanaged_volumes

# Locate the MIB source tree from the rendered compose file and check it is non-empty before stopping anything.
want_mibs=0
if selection_has mibs "${selected[@]}"; then
    want_mibs=1
    resolve_mib_tree
    # Normalises the path and rejects absurd ones. Backing up is not
    # destructive, but "tar -C / -cf -" on a mistyped override is its own kind
    # of accident, and the manifest should record a resolved path.
    assert_safe_tree_dir "$NETMON_MIB_TREE"
    NETMON_MIB_TREE="$NETMON_SAFE_TREE_DIR"
    [ -d "$NETMON_MIB_TREE" ] ||
        die "MIB source tree not found: $NETMON_MIB_TREE ($NETMON_MIB_TREE_SOURCE)"
    mib_tree_files="$(tree_file_count "$NETMON_MIB_TREE")"
    # restore.sh sets NETMON_TREE_ALLOW_NO_FILES for its safety backup: whatever
    # it is about to delete is worth keeping, also links and empty directories.
    mib_tree_kept="$mib_tree_files"
    [ "${NETMON_TREE_ALLOW_NO_FILES:-0}" = 1 ] &&
        mib_tree_kept="$(tree_entry_count "$NETMON_MIB_TREE")"
    [ "$mib_tree_kept" -gt 0 ] ||
        die "MIB source tree holds no files: $NETMON_MIB_TREE"
    info "mib tree:   $NETMON_MIB_TREE ($mib_tree_files files, $NETMON_MIB_TREE_SOURCE)"
fi

# --- restart guard --------------------------------------------------------

# Services running, restarting or paused when we started. All of them are started
# again, including on any failure or interrupt: a backup must never be the reason
# monitoring stayed down. Without this list the copy would not be cold.
if ! listed="$(compose_running_services)" || ! restarting="$(compose_running_services restarting)"; then
    die "could not list the running services; refusing to copy data that one of them may be using (check 'docker compose -p $NETMON_PROJECT ps')"
fi
running_services=()
# An empty listing is not an empty service name.
[ -z "$listed" ] || mapfile -t running_services <<<"$listed"
[ -z "$restarting" ] || warn "services already restarting before the backup: ${restarting//$'\n'/ }"

restarted=0
restart_failed=0
restart_stack() {
    [ "$restarted" -eq 1 ] && return 0
    restarted=1
    [ "$keep_stopped" -eq 1 ] && {
        warn "--keep-stopped: leaving the stack stopped"
        return 0
    }
    [ "${#running_services[@]}" -eq 0 ] && return 0
    info "starting services again: ${running_services[*]}"
    compose start "${running_services[@]}" >/dev/null 2>&1 || {
        restart_failed=1
        warn "could not start services again; check 'docker compose -p $NETMON_PROJECT ps'"
    }
}

# --- logical export -------------------------------------------------------

logical_status="skipped"
logical_counts='{}'

fetch_json() {
    curl -fsS --max-time 60 "$1" 2>/dev/null
}

# fetch_assignment prints the assignment record at the URL $1, or null when the
# web UI answers 404: the MIB is not assigned. Any other failure is an error.
fetch_assignment() {
    local answer
    answer="$(curl -sS --max-time 60 -w '\n%{http_code}' "$1" 2>/dev/null)" || return 1
    case "${answer##*$'\n'}" in
    200) printf '%s' "${answer%$'\n'*}" ;;
    404) printf 'null' ;;
    *) return 1 ;;
    esac
}

# mib_assignments prints the assignment records of the MIB ids on stdin, read
# from the "<url>/<id>/assignment" endpoints below $1. The record of a MIB that
# is not assigned is null; a record that cannot be read is an error.
mib_assignments() {
    local base="$1" assignments='[]' mid rec
    while read -r mid; do
        [ -z "$mid" ] && continue
        rec="$(fetch_assignment "$base/$mid/assignment")" || return 1
        assignments="$(jq -c --argjson m "$mid" --argjson r "$rec" \
            '. + [{mib_id: $m, assignment: $r}]' <<<"$assignments")" || return 1
    done
    printf '%s' "$assignments"
}

# record_count prints the length of the list $2 in the export file $1. A list
# that is absent or null counts as empty; any other answer is an error.
record_count() {
    local count
    count="$(jq --arg key "$2" \
        '.[$key] | if . == null or type == "array" then length else error("not a list") end' \
        "$1" 2>/dev/null)" || return 1
    [[ "$count" =~ ^[0-9]+$ ]] || return 1
    printf '%s' "$count"
}

# export_logical runs as the condition of an "if", where errexit is off, so
# every command that can fail returns 1 itself.
export_logical() {
    local dir="$backup_dir/logical" id
    mkdir -p "$dir" || return 1

    local devices
    devices="$(fetch_json "$NETMON_WEBUI_URL/api/devices")" || return 1
    printf '%s' "$devices" | jq '.' >"$dir/devices.json" || return 1

    local profiles
    profiles="$(fetch_json "$NETMON_WEBUI_URL/api/profiles")" || return 1
    printf '%s' "$profiles" | jq '.' >"$dir/profiles.json" || return 1

    local mibs
    mibs="$(fetch_json "$NETMON_WEBUI_URL/api/mibs")" || return 1
    printf '%s' "$mibs" | jq '.' >"$dir/mibs.json" || return 1

    # Counting first also proves that the lists the loops below read are lists.
    local n_devices n_profiles n_mibs
    n_devices="$(record_count "$dir/devices.json" devices)" || return 1
    n_profiles="$(record_count "$dir/profiles.json" profiles)" || return 1
    n_mibs="$(record_count "$dir/mibs.json" mibs)" || return 1

    # jq -e fails on an empty answer, which plain jq accepts.
    fetch_json "$NETMON_WEBUI_URL/api/poller/config" | jq -e '.' >"$dir/poller-config.json" || return 1

    # Per-device and per-profile MIB assignments, including enablement and OID filters.
    local out='[]' ids assignments
    while read -r id; do
        [ -z "$id" ] && continue
        local dm dp
        dm="$(fetch_json "$NETMON_WEBUI_URL/api/devices/$id/mibs")" || return 1
        dp="$(fetch_json "$NETMON_WEBUI_URL/api/devices/$id/profiles")" || return 1
        ids="$(jq -r '.direct_mibs[]?.id // empty' <<<"$dm")" || return 1
        assignments="$(mib_assignments "$NETMON_WEBUI_URL/api/devices/$id/mibs" <<<"$ids")" || return 1
        out="$(jq -c --argjson i "$id" --argjson m "$dm" --argjson p "$dp" \
            --argjson a "$assignments" \
            '. + [{device_id: $i, mibs: $m, profiles: $p, direct_assignments: $a}]' <<<"$out")" || return 1
    done < <(jq -r '.devices[]?.id // empty' <<<"$devices")
    jq '.' <<<"$out" >"$dir/device-mibs.json" || return 1

    out='[]'
    while read -r id; do
        [ -z "$id" ] && continue
        local pm
        pm="$(fetch_json "$NETMON_WEBUI_URL/api/profiles/$id/mibs")" || return 1
        ids="$(jq -r '.mibs[]?.id // empty' <<<"$pm")" || return 1
        assignments="$(mib_assignments "$NETMON_WEBUI_URL/api/profiles/$id/mibs" <<<"$ids")" || return 1
        out="$(jq -c --argjson i "$id" --argjson m "$pm" --argjson a "$assignments" \
            '. + [{profile_id: $i, mibs: $m, assignments: $a}]' <<<"$out")" || return 1
    done < <(jq -r '.profiles[]?.id // empty' <<<"$profiles")
    jq '.' <<<"$out" >"$dir/profile-mibs.json" || return 1

    logical_counts="{\"devices\":$n_devices,\"profiles\":$n_profiles,\"mibs\":$n_mibs}"
}

# --- run ------------------------------------------------------------------

mkdir -p "$backup_dir"
trap 'restart_stack' EXIT
trap 'trap - EXIT; restart_stack; exit 130' INT
trap 'trap - EXIT; restart_stack; exit 143' TERM

# The logical export must run while the stack is up, so it happens first. It is
# a convenience artifact: its failure is recorded and warned about, but it does
# not fail the physical backup, which is the thing that actually restores.
if [ "$do_logical" -eq 1 ]; then
    info "exporting logical records from $NETMON_WEBUI_URL"
    if export_logical; then
        logical_status="ok"
    else
        logical_status="unavailable"
        warn "logical export failed (web UI unreachable or incomplete); physical backup continues"
        warn "the manifest records logical.status=unavailable"
    fi
fi

if [ "${#running_services[@]}" -gt 0 ]; then
    info "stopping services for a consistent copy: ${running_services[*]}"
    compose stop "${running_services[@]}" >/dev/null
else
    info "no running services; copying volumes as they are"
fi

mkdir -p "$backup_dir/volumes"
volumes_json='[]'
for i in "${!vol_components[@]}"; do
    c="${vol_components[$i]}"
    dvol="${vol_docker[$i]}"
    logical_vol="$(component_volume "$c")"
    # Members are named after the component, not the compose volume.
    member="volumes/$c.tar.gz"
    path="$backup_dir/$member"

    info "archiving $dvol -> $member"
    volume_export "$dvol" | gzip -6 >"$path"

    entries="$(tar_entry_count "$path")" ||
        die "member written but unreadable: $member"
    bytes="$(stat -c %s "$path")"
    sum="$(sha256_of "$path")"

    info "  $entries entries, $(human_bytes "$bytes") compressed"
    volumes_json="$(jq -c \
        --arg component "$c" --arg compose_volume "$logical_vol" \
        --arg docker_volume "$dvol" --arg member "$member" \
        --argjson bytes "$bytes" --argjson entries "$entries" --arg sha256 "$sum" \
        '. + [{component: $component, compose_volume: $compose_volume,
               docker_volume: $docker_volume, member: $member,
               bytes: $bytes, entries: $entries, sha256: $sha256}]' <<<"$volumes_json")"
done

# --- MIB source tree ------------------------------------------------------

# Archived like a volume but recorded in trees[], not volumes[].
trees_json='[]'
if [ "$want_mibs" -eq 1 ]; then
    mkdir -p "$backup_dir/trees"
    member="trees/mibs.tar.gz"
    path="$backup_dir/$member"

    info "archiving $NETMON_MIB_TREE -> $member"
    tree_export "$NETMON_MIB_TREE" | gzip -6 >"$path"

    entries="$(tar_entry_count "$path")" ||
        die "member written but unreadable: $member"
    bytes="$(stat -c %s "$path")"
    sum="$(sha256_of "$path")"

    info "  $entries entries, $mib_tree_files files, $(human_bytes "$bytes") compressed"
    trees_json="$(jq -c \
        --arg component "mibs" --arg source_path "$NETMON_MIB_TREE" \
        --arg mount_target "$NETMON_MIB_MOUNT_TARGET" --arg member "$member" \
        --argjson bytes "$bytes" --argjson entries "$entries" \
        --argjson files "$mib_tree_files" \
        --argjson source_bytes "$(tree_bytes "$NETMON_MIB_TREE")" \
        --arg sha256 "$sum" \
        '. + [{component: $component, source_path: $source_path,
               mount_target: $mount_target, member: $member,
               bytes: $bytes, entries: $entries, files: $files,
               source_bytes: $source_bytes, sha256: $sha256}]' <<<"$trees_json")"
fi

# --- configuration --------------------------------------------------------

config_json='[]'
want_config=0
selection_has config "${selected[@]}" && want_config=1

mkdir -p "$backup_dir/config" "$backup_dir/config/reference"
for f in "${NETMON_CONFIG_FILES[@]}"; do
    src="$NETMON_REPO_ROOT/$f"
    [ -f "$src" ] || {
        warn "config file missing, not backed up: $f"
        continue
    }
    cp -p "$src" "$backup_dir/config/$f"
    config_json="$(jq -c --arg path "$f" --arg sha256 "$(sha256_of "$src")" \
        --argjson restorable "$([ "$want_config" -eq 1 ] && echo true || echo false)" \
        '. + [{path: $path, sha256: $sha256, restorable: $restorable}]' <<<"$config_json")"
done

# Recorded for provenance and compatibility checking only. Never restored.
for f in "${NETMON_REFERENCE_FILES[@]}"; do
    src="$NETMON_REPO_ROOT/$f"
    [ -f "$src" ] && cp -p "$src" "$backup_dir/config/reference/$f"
done

restart_stack
trap - EXIT INT TERM

# --- manifest -------------------------------------------------------------

images_json='[]'
while IFS=$'\t' read -r svc image id; do
    [ -z "$svc" ] && continue
    images_json="$(jq -c --arg service "$svc" --arg image "$image" --arg image_id "$id" \
        '. + [{service: $service, image: $image, image_id: $image_id}]' <<<"$images_json")"
done < <(compose_service_images)

compose_sha="$(sha256_of "$NETMON_COMPOSE_FILE")"
compose_volumes_json="$(compose_volume_names | jq -R . | jq -sc .)"
selected_json="$(printf '%s\n' "${selected[@]}" | jq -R . | jq -sc .)"

jq -n \
    --argjson schema_version "$NETMON_MANIFEST_SCHEMA" \
    --arg backup_name "$backup_name" \
    --arg created_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    --arg created_by "${USER:-unknown}@$(hostname)" \
    --arg consistency "cold-offline" \
    --arg tool "backup.sh" \
    --arg project "$NETMON_PROJECT" \
    --arg compose_file "$(basename "$NETMON_COMPOSE_FILE")" \
    --arg compose_file_sha256 "$compose_sha" \
    --argjson compose_volumes "$compose_volumes_json" \
    --argjson components "$selected_json" \
    --argjson volumes "$volumes_json" \
    --argjson trees "$trees_json" \
    --argjson config_files "$config_json" \
    --argjson images "$images_json" \
    --arg logical_status "$logical_status" \
    --argjson logical_counts "$logical_counts" \
    --arg docker_version "$("$DOCKER" version --format '{{.Server.Version}}' 2>/dev/null || echo unknown)" \
    --arg compose_version "$("$DOCKER" compose version --short 2>/dev/null || echo unknown)" \
    '{
        schema_version: $schema_version,
        backup_name: $backup_name,
        created_at: $created_at,
        created_by: $created_by,
        tool: $tool,
        consistency: $consistency,
        components: $components,
        compose: {
            project: $project,
            file: $compose_file,
            file_sha256: $compose_file_sha256,
            volumes: $compose_volumes
        },
        images: $images,
        volumes: $volumes,
        trees: $trees,
        config_files: $config_files,
        logical: { status: $logical_status, counts: $logical_counts },
        host: { docker_version: $docker_version, compose_version: $compose_version }
    }' >"$(manifest_path "$backup_dir")"

# checksums.sha256 covers every file in the backup including the manifest, so
# tampering or bit rot anywhere in the tree is detectable with sha256sum -c
# alone, without this tooling.
(
    cd "$backup_dir"
    # Written to a temporary file and moved into place so the checksum list is
    # not itself a member of the tree being hashed.
    find . -type f -print0 | sort -z | xargs -0 sha256sum >../."$backup_name".sums
    mv "../.$backup_name.sums" checksums.sha256
)

rule
info "backup complete: $backup_dir"
info "  consistency: cold-offline (stack stopped during volume copy)"
info "  components:  ${selected[*]}"
info "  logical:     $logical_status"
info "  total size:  $(human_bytes "$(du -sb "$backup_dir" | cut -f1)")"
rule
info "verify with: scripts/restore.sh --from '$backup_dir' --verify-only"

# restore.sh reads status 3 as "complete backup, failed restart".
if [ "$restart_failed" -eq 1 ]; then
    warn "the backup is complete: $backup_dir"
    if listed="$(compose_running_services running)"; then
        mapfile -t services_up <<<"$listed"
        services_down=()
        for svc in "${running_services[@]}"; do
            selection_has "$svc" "${services_up[@]}" || services_down+=("$svc")
        done
        warn "but starting the services again failed; services not running: ${services_down[*]:-none}"
    else
        warn "but starting the services again failed, and their state could not be checked (check 'docker compose -p $NETMON_PROJECT ps')"
    fi
    exit 3
fi
