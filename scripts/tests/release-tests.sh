#!/usr/bin/env bash
# Tests for the release scripts, Makefile targets and release workflows, in scratch repositories with a bare origin. Usage: release-tests.sh [test-name-substring]

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/../.." && pwd)"
SCRIPTS="$REPO_DIR/scripts"

PASS=0
FAIL=0
FAILED_TESTS=()

OUT=""

# run captures a command's combined output into $OUT and returns its status.
run() {
    set +e
    OUT="$("$@" 2>&1)"
    local status=$?
    set -e
    return $status
}

expect_success() {
    local desc="$1"
    shift
    if ! run "$@"; then
        printf '    FAIL: %s: expected success, got failure\n%s\n' "$desc" "$OUT" >&2
        return 1
    fi
}

expect_failure() {
    local desc="$1"
    shift
    if run "$@"; then
        printf '    FAIL: %s: expected failure, but it succeeded\n%s\n' "$desc" "$OUT" >&2
        return 1
    fi
}

expect_output() {
    local desc="$1" needle="$2"
    case "$OUT" in
        *"$needle"*) ;;
        *)
            printf '    FAIL: %s: output did not contain %q\n%s\n' "$desc" "$needle" "$OUT" >&2
            return 1
            ;;
    esac
}

expect_equal() {
    local desc="$1" want="$2" got="$3"
    if [ "$want" != "$got" ]; then
        printf '    FAIL: %s:\n      want %q\n      got  %q\n' "$desc" "$want" "$got" >&2
        return 1
    fi
}

# --- fixtures -------------------------------------------------------------

# new_repo makes a released-at-v0.1.3 repository on main in $REPO, with one
# pending fragment and an "origin" remote ($BARE) holding main and the tag.
new_repo() {
    REPO="$TMPDIR_TEST/repo"
    BARE="$TMPDIR_TEST/repo.git"
    rm -rf "$REPO" "$BARE"
    git init -q --bare "$BARE"
    git init -q "$REPO"
    (
        cd "$REPO"
        echo 0.1.3 >VERSION
        mkdir changelog.d
        echo "# changelog.d" >changelog.d/README.md
        printf '### Added\n\n- release targets\n' >changelog.d/179-release.md
        git add -A
        git commit -q -m initial
        git tag v0.1.3
        git remote add origin "$BARE"
        git push -q origin main refs/tags/v0.1.3
    )
}

# state prints everything a refused release must leave alone.
state() {
    git -C "$REPO" symbolic-ref --quiet HEAD || true
    git -C "$REPO" rev-parse HEAD
    git -C "$REPO" status --porcelain
    git -C "$REPO" branch --list --format='%(refname)'
    git -C "$REPO" tag -l
    git -C "$BARE" branch --list --format='%(refname) %(objectname)'
    git -C "$BARE" tag -l
}

# release KIND VERSION runs scripts/release.sh in $REPO.
release() {
    local kind="$1" version="$2"
    shift 2
    (cd "$REPO" && env VERSION="$version" "$@" "$SCRIPTS/release.sh" "$kind")
}

# refused KIND VERSION NEEDLE: the release is refused, says NEEDLE, and the
# repository and its remote are exactly as they were.
refused() {
    local kind="$1" version="$2" needle="$3"
    shift 3
    local before
    before="$(state)"
    expect_failure "$kind $version refused" release "$kind" "$version" "$@" || return 1
    expect_output "$kind $version refusal" "$needle" || return 1
    expect_equal "$kind $version left the repository alone" "$before" "$(state)"
}

# --- kinds ----------------------------------------------------------------

test_each_kind_refuses_the_other_kinds() {
    new_repo
    refused alpha v0.1.4-rc.1 "'v0.1.4-rc.1' is not vX.Y.Z-alpha; make release-alpha cuts only that kind" || return 1
    refused alpha v0.1.4 "'v0.1.4' is not vX.Y.Z-alpha;" || return 1
    refused candidate v0.1.4-alpha "'v0.1.4-alpha' is not vX.Y.Z-rc.N; make release-candidate cuts only that kind" || return 1
    refused candidate v0.1.4 "'v0.1.4' is not vX.Y.Z-rc.N;" || return 1
    refused release v0.1.4-alpha "'v0.1.4-alpha' is not vX.Y.Z; make release cuts only that kind" || return 1
    refused release v0.1.4-rc.1 "'v0.1.4-rc.1' is not vX.Y.Z;"
}

# The real targets, in this checkout: the kind is refused before the branch,
# the tree or the remote is looked at, so nothing here is touched.
test_make_targets_refuse_the_other_kinds() {
    local target version want
    while read -r target version want; do
        expect_failure "make $target VERSION=$version" make -C "$REPO_DIR" --no-print-directory "$target" "VERSION=$version" || return 1
        expect_output "make $target VERSION=$version" "is not $want; make $target cuts only that kind" || return 1
    done <<'EOF'
release-alpha v0.1.4-rc.1 vX.Y.Z-alpha
release-alpha v0.1.4 vX.Y.Z-alpha
release-candidate v0.1.4-alpha vX.Y.Z-rc.N
release-candidate v0.1.4 vX.Y.Z-rc.N
release v0.1.4-alpha vX.Y.Z
release v0.1.4-rc.1 vX.Y.Z
EOF
}

test_unknown_or_missing_kind_is_a_usage_error() {
    new_repo
    local kind
    for kind in "" any rc Release; do
        refused "$kind" v0.1.4 "usage:" || return 1
    done
    expect_failure "no kind" bash -c "cd '$REPO' && VERSION=v0.1.4 '$SCRIPTS/release.sh'" || return 1
    expect_output "no kind" "usage:"
}

test_candidate_and_release_require_an_explicit_version() {
    new_repo
    refused candidate "" "state the version explicitly: make release-candidate VERSION=vX.Y.Z-rc.N" || return 1
    refused release "" "state the version explicitly: make release VERSION=vX.Y.Z" || return 1
    expect_failure "make release-candidate with no VERSION" make -C "$REPO_DIR" --no-print-directory release-candidate || return 1
    expect_output "make release-candidate with no VERSION" "state the version explicitly"
}

test_malformed_versions_are_refused() {
    new_repo
    local forms="is not vX.Y.Z, vX.Y.Z-alpha or vX.Y.Z-rc.N"
    refused candidate v0.1.4-rc.0 "$forms" || return 1
    refused candidate v0.1.4-rc.01 "$forms" || return 1
    refused candidate v0.1.4-rc "$forms" || return 1
    refused candidate v0.1.4-beta "$forms" || return 1
    refused release v0.1.4-beta "$forms" || return 1
    refused candidate v0.1.4-rc.1-alpha "$forms" || return 1
    refused candidate 0.1.4-rc.1 "$forms" || return 1
    refused release v0.1 "$forms" || return 1
    refused release v0.01.4 "$forms" || return 1
    refused release v0.1.4+build "characters no release version does" || return 1
    refused candidate $'v0.1.4-rc.1\nv0.1.4-rc.2' "characters no release version does"
}

# --- dry run and the default alpha ----------------------------------------

test_dry_run_prints_the_branch_and_writes_nothing() {
    new_repo
    local before
    before="$(state)"
    expect_success "dry run" release candidate v0.1.4-rc.1 DRY_RUN=1 || return 1
    expect_output "dry run names the branch" "would prepare v0.1.4-rc.1 (candidate) on release/v0.1.4-rc.1" || return 1
    expect_output "dry run names the remote" "push the branch to origin" || return 1
    expect_output "dry run names the fragment" "folding changelog.d/179-release.md" || return 1
    expect_equal "dry run wrote nothing" "$before" "$(state)"
}

test_alpha_defaults_to_the_next_patch() {
    new_repo
    expect_success "alpha dry run without a version" release alpha "" DRY_RUN=1 || return 1
    expect_output "next patch alpha" "would prepare v0.1.4-alpha (alpha)"
}

test_dry_run_takes_only_one() {
    new_repo
    refused alpha v0.1.4-alpha "DRY_RUN is 'yes'" DRY_RUN=yes
}

# commit_and_push commits whatever the test changed in $REPO and pushes main,
# so the release's clean-tree and remote-main checks pass.
commit_and_push() {
    git -C "$REPO" add -A
    git -C "$REPO" commit -q -m "$1"
    git -C "$REPO" push -q origin main
}

# A dry run validates the fold the release would make, and still writes
# nothing when it fails.
test_dry_run_refuses_what_the_fold_would_refuse() {
    local file content needle
    while IFS='|' read -r file content needle; do
        new_repo
        printf '%b' "$content" >"$REPO/$file"
        commit_and_push "$file"
        refused candidate v0.1.4-rc.1 "$needle" DRY_RUN=1 || return 1
    done <<'EOF'
changelog.d/180-bad.md|- no heading\n|"- no heading" is outside a "### " heading
changelog.d/180-bad.md|## Added\n\n- wrong level\n|is not a "### " subsection
changelog.d/179-release.md|\n\n|nothing to release
CHANGELOG.md|# Changelog\n\n## [Unreleased]\n\n## [0.1.4-rc.1] - 2026-01-01\n\n### Added\n\n- x\n|already has a section for 0.1.4-rc.1
CHANGELOG.md|# Changelog\n\n## [0.1.3] - 2026-01-01\n\n### Added\n\n- x\n|has no '## [Unreleased]' heading
EOF
}

# --- refusals before anything is written ----------------------------------

test_another_branch_is_refused() {
    new_repo
    git -C "$REPO" checkout -q -b topic
    refused candidate v0.1.4-rc.1 "releases are cut from main; you are on topic"
}

test_dirty_tree_is_refused() {
    new_repo
    echo x >"$REPO/stray.txt"
    refused candidate v0.1.4-rc.1 "working tree not clean"
}

test_existing_tag_is_refused() {
    new_repo
    git -C "$REPO" tag v0.1.4-rc.1
    refused candidate v0.1.4-rc.1 "already exists locally"
}

test_tag_on_the_remote_is_refused() {
    new_repo
    git -C "$REPO" tag v0.1.4-rc.1
    git -C "$REPO" push -q origin refs/tags/v0.1.4-rc.1
    git -C "$REPO" tag -d v0.1.4-rc.1 >/dev/null
    refused candidate v0.1.4-rc.1 "already exists on origin"
}

test_unreachable_remote_fails_closed() {
    new_repo
    git -C "$REPO" remote set-url origin "$TMPDIR_TEST/missing.git"
    refused candidate v0.1.4-rc.1 "could not query origin"
}

test_missing_remote_is_refused() {
    new_repo
    git -C "$REPO" remote remove origin
    refused candidate v0.1.4-rc.1 "no 'origin' remote"
}

# The release branch goes to the remote main tracks, whatever it is named, so
# a clone whose GitHub remote is not "origin" releases to the right place.
test_release_pushes_to_the_remote_main_tracks() {
    new_repo
    git -C "$REPO" remote rename origin github
    git -C "$REPO" config branch.main.remote github
    expect_success "release to the upstream" release candidate v0.1.4-rc.1 || return 1
    expect_output "names the upstream" "release/v0.1.4-rc.1 pushed to github" || return 1
    prepared v0.1.4-rc.1
}

test_release_remote_overrides_the_upstream() {
    new_repo
    git -C "$REPO" remote rename origin github
    git -C "$REPO" config branch.main.remote nowhere
    expect_success "RELEASE_REMOTE" release candidate v0.1.4-rc.1 RELEASE_REMOTE=github || return 1
    expect_output "names RELEASE_REMOTE" "release/v0.1.4-rc.1 pushed to github" || return 1
    prepared v0.1.4-rc.1
}

# RELEASE_GIT commits and pushes; the scratch wrapper logs what it was given.
test_release_git_commits_and_pushes() {
    new_repo
    local wrapper="$TMPDIR_TEST/wrapper"
    printf '#!/bin/sh\necho "$*" >>"%s/wrapper.log"\nexec git "$@"\n' "$TMPDIR_TEST" >"$wrapper"
    chmod +x "$wrapper"
    expect_success "RELEASE_GIT" release candidate v0.1.4-rc.1 RELEASE_GIT="$wrapper" || return 1
    prepared v0.1.4-rc.1 || return 1
    run cat "$TMPDIR_TEST/wrapper.log" || return 1
    expect_output "wrapper committed" "commit -q -m chore(release): v0.1.4-rc.1" || return 1
    expect_output "wrapper pushed" "push -q origin refs/heads/release/v0.1.4-rc.1:refs/heads/release/v0.1.4-rc.1"
}

test_local_main_ahead_of_the_remote_is_refused() {
    new_repo
    git -C "$REPO" commit -q --allow-empty -m unpushed
    refused candidate v0.1.4-rc.1 "local main is not origin's main"
}

# A main someone else moved on: the release would be cut from a stale main.
test_stale_main_is_refused() {
    new_repo
    local other="$TMPDIR_TEST/other"
    git clone -q "$BARE" "$other"
    git -C "$other" commit -q --allow-empty -m "merged elsewhere"
    git -C "$other" push -q origin main
    refused candidate v0.1.4-rc.1 "local main is not origin's main"
}

test_existing_release_branch_is_refused() {
    new_repo
    git -C "$REPO" branch release/v0.1.4-rc.1
    refused candidate v0.1.4-rc.1 "branch release/v0.1.4-rc.1 already exists locally" || return 1
    git -C "$REPO" push -q origin release/v0.1.4-rc.1
    git -C "$REPO" branch -q -D release/v0.1.4-rc.1
    refused candidate v0.1.4-rc.1 "branch release/v0.1.4-rc.1 already exists on origin"
}

test_version_must_move_forward() {
    new_repo
    refused alpha v0.1.3-alpha "v0.1.3-alpha is not greater than v0.1.3 (the VERSION file)" || return 1
    refused release v0.1.2 "v0.1.2 is not greater than v0.1.3" || return 1
    # The tag check comes first for a version that was already released.
    refused release v0.1.3 "tag v0.1.3 already exists locally"
}

test_version_must_be_above_every_release_tag() {
    new_repo
    git -C "$REPO" tag v0.1.4-rc.1
    git -C "$REPO" push -q origin refs/tags/v0.1.4-rc.1
    refused alpha v0.1.4-alpha "v0.1.4-alpha is not greater than v0.1.4-rc.1 (tag v0.1.4-rc.1)"
}

test_nothing_to_release_is_refused() {
    new_repo
    git -C "$REPO" rm -q changelog.d/179-release.md
    git -C "$REPO" commit -q -m "drop the fragment"
    git -C "$REPO" push -q origin main
    refused candidate v0.1.4-rc.1 "nothing to release"
}

# --- preparing the release PR -------------------------------------------------

# prepared VERSION: the remote holds release/VERSION one commit past its main,
# carrying VERSION and the assembled CHANGELOG with no fragment left; main and
# the tags on the remote are as new_repo left them, no tag exists locally, and
# the checkout is on the clean release branch.
prepared() {
    local version="$1" branch="release/$1"
    expect_equal "$version: remote main untouched" "$(git -C "$BARE" rev-parse 'v0.1.3^{commit}')" "$(git -C "$BARE" rev-parse main)" || return 1
    expect_equal "$version: no tag on the remote" "v0.1.3" "$(git -C "$BARE" tag -l)" || return 1
    expect_equal "$version: no tag created locally" "v0.1.3" "$(git -C "$REPO" tag -l)" || return 1
    expect_equal "$version: branch one commit past main" "$(git -C "$BARE" rev-parse main)" "$(git -C "$BARE" rev-parse "$branch^")" || return 1
    expect_equal "$version: commit subject" "chore(release): $version" "$(git -C "$BARE" log -1 --format=%s "$branch")" || return 1
    expect_equal "$version: VERSION" "${version#v}" "$(git -C "$BARE" show "$branch:VERSION")" || return 1
    expect_equal "$version: fragments folded" "changelog.d/README.md" "$(git -C "$BARE" ls-tree -r --name-only "$branch" changelog.d)" || return 1
    run git -C "$BARE" show "$branch:CHANGELOG.md" || return 1
    expect_output "$version: CHANGELOG section" "## [${version#v}] - " || return 1
    expect_output "$version: CHANGELOG entry" "- release targets" || return 1
    expect_equal "$version: on the release branch" "$branch" "$(git -C "$REPO" symbolic-ref --short HEAD)" || return 1
    expect_equal "$version: local branch is the pushed one" "$(git -C "$BARE" rev-parse "$branch")" "$(git -C "$REPO" rev-parse HEAD)" || return 1
    expect_equal "$version: tree clean" "" "$(git -C "$REPO" status --porcelain)"
}

# merge_and_tag VERSION does what merging the release PR and auto-release.yml
# do: main moves to the release branch and the merged commit is tagged.
merge_and_tag() {
    local version="$1"
    git -C "$REPO" checkout -q main
    git -C "$REPO" merge -q --ff-only "release/$version"
    git -C "$REPO" push -q origin main
    git -C "$REPO" tag -a -m "go-netmon $version" "$version"
    git -C "$REPO" push -q origin "refs/tags/$version"
}

test_each_kind_prepares_a_release_branch() {
    local kind version
    while read -r kind version; do
        new_repo
        expect_success "$kind $version" release "$kind" "$version" || return 1
        expect_output "$kind $version pushed" "release/$version pushed to origin; nothing was pushed to main and no tag was created" || return 1
        expect_output "$kind $version PR command" "gh pr create --base main --head release/$version --title \"chore(release): $version\"" || return 1
        prepared "$version" || return 1
    done <<'EOF'
alpha v0.1.4-alpha
candidate v0.1.4-rc.1
candidate v0.1.4-rc.12
release v0.1.4
release v0.2.0
EOF
}

test_default_alpha_prepares_the_next_patch() {
    new_repo
    expect_success "alpha without a version" release alpha "" || return 1
    prepared v0.1.4-alpha
}

# Each release is prepared from main after the previous one merged and was
# tagged, and is checked against what is already tagged.
test_candidates_follow_one_another() {
    new_repo
    expect_success "rc.1" release candidate v0.1.4-rc.1 || return 1
    merge_and_tag v0.1.4-rc.1
    refused candidate v0.1.4-rc.1 "already exists locally" || return 1
    printf '### Fixed\n\n- a second candidate\n' >"$REPO/changelog.d/180-fix.md"
    commit_and_push fix
    refused alpha v0.1.4-alpha "is not greater than" || return 1
    expect_success "rc.2" release candidate v0.1.4-rc.2 || return 1
    merge_and_tag v0.1.4-rc.2
    printf '### Fixed\n\n- final\n' >"$REPO/changelog.d/181-final.md"
    commit_and_push final
    expect_success "v0.1.4" release release v0.1.4 || return 1
    expect_equal "tags on the remote" "$(printf 'v0.1.3\nv0.1.4-rc.1\nv0.1.4-rc.2')" "$(git -C "$BARE" tag -l)" || return 1
    expect_equal "release branches on the remote" "$(printf 'release/v0.1.4\nrelease/v0.1.4-rc.1\nrelease/v0.1.4-rc.2')" "$(git -C "$BARE" branch --list 'release/*' --format='%(refname:short)')"
}

test_failed_push_says_how_to_undo() {
    new_repo
    local before_main
    before_main="$(git -C "$BARE" rev-parse main)"
    # A remote that answers ls-remote but refuses the push.
    printf '#!/bin/sh\nexit 1\n' >"$BARE/hooks/pre-receive"
    chmod +x "$BARE/hooks/pre-receive"
    expect_failure "rejected push" release candidate v0.1.4-rc.1 || return 1
    expect_output "undo instructions" "git checkout main && git branch -D release/v0.1.4-rc.1" || return 1
    expect_equal "no branch reached the remote" "main" "$(git -C "$BARE" branch --list --format='%(refname:short)')" || return 1
    expect_equal "remote main untouched" "$before_main" "$(git -C "$BARE" rev-parse main)" || return 1
    expect_equal "no tag anywhere" "v0.1.3 v0.1.3" "$(git -C "$BARE" tag -l) $(git -C "$REPO" tag -l)"
}

# undo_restores_main VERSION BEFORE: the output of the failed release names the
# undo command, and running that command as printed gives back state BEFORE.
undo_restores_main() {
    local version="$1" before="$2" undo
    undo="git add -A && git checkout -f main && git branch -D release/$version"
    expect_output "$version: undo steps" "$undo" || return 1
    expect_success "$version: the printed undo" bash -c "cd '$REPO' && $undo" || return 1
    expect_equal "$version: the undo restored everything" "$before" "$(state)" || return 1
}

# The commit fails with every release file already changed, both with a
# CHANGELOG.md in main and with none, where the fold leaves a new file.
test_failed_commit_says_how_to_undo() {
    local changelog before
    for changelog in absent present; do
        new_repo
        if [ "$changelog" = present ]; then
            printf '# Changelog\n\n## [Unreleased]\n' >"$REPO/CHANGELOG.md"
            commit_and_push changelog
        fi
        before="$(state)"
        printf '#!/bin/sh\necho "hook says no"\nexit 1\n' >"$REPO/.git/hooks/pre-commit"
        chmod +x "$REPO/.git/hooks/pre-commit"
        expect_failure "failing commit hook" release candidate v0.1.4-rc.1 || return 1
        expect_output "the hook's own output" "hook says no" || return 1
        undo_restores_main v0.1.4-rc.1 "$before" || return 1
        # Undone, the release is not refused a second time.
        rm -f -- "${REPO:?}/.git/hooks/pre-commit"
        expect_success "second run" release candidate v0.1.4-rc.1 || return 1
    done
}

# The fold and the tag check run on the release branch too: a copy of the
# scripts whose tag check, or whose fold after --check, fails.
test_failed_fold_or_tag_check_says_how_to_undo() {
    local real="$SCRIPTS" script before SCRIPTS="$TMPDIR_TEST/scripts"
    for script in release-check-tag.sh changelog-assemble.sh; do
        new_repo
        rm -rf -- "${TMPDIR_TEST:?}/scripts"
        cp -R "$real" "$SCRIPTS"
        # shellcheck disable=SC2016  # the stub's own text
        printf '#!/bin/sh\n[ "$1" = --check ] && exit 0\necho "%s says no"\nexit 1\n' "$script" >"${SCRIPTS:?}/${script:?}"
        before="$(state)"
        expect_failure "failing $script" release candidate v0.1.4-rc.1 || return 1
        expect_output "failing $script" "$script says no" || return 1
        undo_restores_main v0.1.4-rc.1 "$before" || return 1
    done
}

# --- changelog-assemble.sh --------------------------------------------------

test_assemble_groups_headings_and_keeps_history() {
    new_repo
    (
        cd "$REPO"
        printf '# Changelog\n\n## [Unreleased]\n\n### Fixed\n\n- from unreleased\n\n## [0.1.3] - 2026-01-01\n\n### Added\n\n- old entry\n' >CHANGELOG.md
        printf '### Fixed\n\n- a fix with a \\\\backslash\n\n### Changed — BREAKING: wire format\n\n- breaking\n' >changelog.d/180-fix.md
        printf '### Security\n\n- tls\n\n### Added\n\n- second add\n' >changelog.d/181-sec.md
    )
    expect_success "assemble" bash -c "cd '$REPO' && '$SCRIPTS/changelog-assemble.sh' v0.1.4 2026-10-11" || return 1
    local want
    want="$(printf '%s\n' \
        '# Changelog' '' '## [Unreleased]' '' '## [0.1.4] - 2026-10-11' '' \
        '### Added' '' '- release targets' '- second add' '' \
        '### Fixed' '' '- from unreleased' '- a fix with a \\backslash' '' \
        '### Security' '' '- tls' '' \
        '### Changed — BREAKING: wire format' '' '- breaking' '' \
        '## [0.1.3] - 2026-01-01' '' '### Added' '' '- old entry')"
    expect_equal "assembled CHANGELOG" "$want" "$(cat "$REPO/CHANGELOG.md")" || return 1
    expect_equal "fragments deleted" "changelog.d/README.md" "$(cd "$REPO" && echo changelog.d/*)"
}

test_assemble_refuses_text_outside_a_heading() {
    new_repo
    printf -- '- no heading\n' >"$REPO/changelog.d/180-bad.md"
    expect_failure "malformed fragment" bash -c "cd '$REPO' && '$SCRIPTS/changelog-assemble.sh' v0.1.4" || return 1
    expect_output "names the fragment" "changelog.d/180-bad.md" || return 1
    expect_equal "nothing changed" "?? changelog.d/180-bad.md" "$(git -C "$REPO" status --porcelain)"
}

test_assemble_refuses_a_version_already_in_the_changelog() {
    new_repo
    printf '# Changelog\n\n## [Unreleased]\n\n## [0.1.4] - 2026-01-01\n\n### Added\n\n- x\n' >"$REPO/CHANGELOG.md"
    expect_failure "duplicate section" bash -c "cd '$REPO' && '$SCRIPTS/changelog-assemble.sh' v0.1.4" || return 1
    expect_output "duplicate section" "already has a section for 0.1.4"
}

# --- release-notes.sh and release-check-tag.sh -----------------------------

test_notes_match_the_exact_version() {
    new_repo
    printf '# Changelog\n\n## [Unreleased]\n\n## [0.1.40] - 2026-02-01\n\n### Added\n\n- forty\n\n## [0.1.4] - 2026-01-01\n\n### Added\n\n- four\n' >"$REPO/CHANGELOG.md"
    expect_success "notes" bash -c "cd '$REPO' && '$SCRIPTS/release-notes.sh' v0.1.4" || return 1
    expect_equal "notes body" "$(printf '### Added\n\n- four')" "$OUT" || return 1
    expect_failure "no section" bash -c "cd '$REPO' && '$SCRIPTS/release-notes.sh' v0.1.5" || return 1
    expect_output "no section" "no section for ## [0.1.5]"
}

test_notes_refuse_an_empty_section() {
    new_repo
    printf '# Changelog\n\n## [Unreleased]\n\n## [0.1.4] - 2026-01-01\n\n## [0.1.3] - 2026-01-01\n\n- x\n' >"$REPO/CHANGELOG.md"
    expect_failure "empty section" bash -c "cd '$REPO' && '$SCRIPTS/release-notes.sh' v0.1.4" || return 1
    expect_output "empty section" "is empty"
}

# check_tag runs release-check-tag.sh in $REPO.
check_tag() {
    (cd "$REPO" && "$SCRIPTS/release-check-tag.sh" "$@")
}

test_check_tag_reconciles_tag_version_and_changelog() {
    new_repo
    expect_success "release" release candidate v0.1.4-rc.1 || return 1
    # Before the merge the release commit is on its branch, not on main.
    expect_failure "not merged yet" check_tag v0.1.4-rc.1 refs/heads/main || return 1
    expect_success "consistent before the merge" check_tag v0.1.4-rc.1 || return 1
    merge_and_tag v0.1.4-rc.1
    expect_success "consistent" check_tag v0.1.4-rc.1 refs/heads/main || return 1
    expect_failure "other tag" check_tag v0.1.4-rc.2 || return 1
    expect_output "other tag" "VERSION holds '0.1.4-rc.1', the tag v0.1.4-rc.2 needs '0.1.4-rc.2'" || return 1

    echo "- leftover" >"$REPO/changelog.d/182-late.md"
    expect_failure "leftover fragment" check_tag v0.1.4-rc.1 || return 1
    expect_output "leftover fragment" "fragment changelog.d/182-late.md was never folded" || return 1
    rm "$REPO/changelog.d/182-late.md"

    (cd "$REPO" && awk '{ print } /^## \[Unreleased\]/ { print ""; print "- pending" }' CHANGELOG.md >c.tmp && mv c.tmp CHANGELOG.md)
    expect_failure "unreleased entries" check_tag v0.1.4-rc.1 || return 1
    expect_output "unreleased entries" "still has entries under [Unreleased]" || return 1
    git -C "$REPO" checkout -q -- CHANGELOG.md

    git -C "$REPO" checkout -q -b topic
    git -C "$REPO" commit -q --allow-empty -m "off main"
    expect_failure "not on main" check_tag v0.1.4-rc.1 refs/heads/main || return 1
    expect_output "not on main" "is not on refs/heads/main"
}

# --- release.yml --------------------------------------------------------------

# workflow_job_runs FILE JOB prints the one-line `run:` commands of JOB.
workflow_job_runs() {
    awk -v job="  $2:" '
        $0 == job { in_job = 1; next }
        in_job && /^  [^ ]/ { exit }
        in_job && /^ *(- )?run: / { sub(/^ *(- )?run: /, ""); print }
    ' "$1"
}

# workflow_needs FILE JOB prints JOB's needs, one per line.
workflow_needs() {
    awk -v job="  $2:" '
        $0 == job { in_job = 1; next }
        in_job && /^  [^ ]/ { exit }
        in_job && /^    needs: \[/ {
            sub(/^    needs: \[/, ""); sub(/\].*/, ""); gsub(/ /, "")
            n = split($0, a, ","); for (i = 1; i <= n; i++) print a[i]
        }
    ' "$1"
}

# release_gate_matches_ci CI_YML RELEASE_YML: publish and image need verify and every CI Passed job, running the same commands as ci.yml.
release_gate_matches_ci() {
    local ci="$1" rel="$2" job needs want consumer
    local -a gate
    mapfile -t gate < <(workflow_needs "$ci" ci-passed)
    [ "${#gate[@]}" -gt 0 ] || { printf '    ci.yml: CI Passed needs no job this test can read\n' >&2; return 1; }
    for consumer in publish image; do
        needs="$(workflow_needs "$rel" "$consumer")"
        for job in verify "${gate[@]}"; do
            case $'\n'"$needs"$'\n' in
                *$'\n'"$job"$'\n'*) ;;
                *) printf '    release.yml: %s does not need %s\n' "$consumer" "$job" >&2; return 1 ;;
            esac
        done
    done
    for job in "${gate[@]}"; do
        want="$(workflow_job_runs "$ci" "$job")"
        [ -n "$want" ] || { printf '    ci.yml: job %s runs nothing this test can read\n' "$job" >&2; return 1; }
        expect_equal "release.yml job $job runs what ci.yml's does" "$want" "$(workflow_job_runs "$rel" "$job")" || return 1
    done
}

# A release is published only after everything CI gates main on passed on
# the tagged commit.
test_release_workflow_gates_on_everything_ci_gates_on() {
    local ci="$REPO_DIR/.github/workflows/ci.yml" rel="$REPO_DIR/.github/workflows/release.yml"
    expect_success "release.yml gate" release_gate_matches_ci "$ci" "$rel" || return 1

    # The check itself catches a dropped command and a dropped need.
    awk '!/run: make security$/' "$rel" >"$TMPDIR_TEST/no-security.yml"
    expect_failure "a gate job without make security" release_gate_matches_ci "$ci" "$TMPDIR_TEST/no-security.yml" || return 1
    expect_output "a gate job without make security" "job security" || return 1
    awk '/^  publish:$/ { p = 1 } p { sub(/needs: \[verify, lint, /, "needs: [verify, ") } { print }' "$rel" >"$TMPDIR_TEST/no-lint.yml"
    expect_failure "publish without lint" release_gate_matches_ci "$ci" "$TMPDIR_TEST/no-lint.yml" || return 1
    expect_output "publish without lint" "publish does not need lint" || return 1
    awk '/^  image:$/ { p = 1 } /^  manifest:$/ { p = 0 } p { sub(/needs: \[verify, lint, /, "needs: [verify, ") } { print }' "$rel" >"$TMPDIR_TEST/image-no-lint.yml"
    expect_failure "image without lint" release_gate_matches_ci "$ci" "$TMPDIR_TEST/image-no-lint.yml" || return 1
    expect_output "image without lint" "image does not need lint"
}

# The release is published from the assets the workflow built and the image
# tags it wrote, so publish waits for both.
test_publish_needs_the_archives_and_the_images() {
    local needs
    needs="$(workflow_needs "$REPO_DIR/.github/workflows/release.yml" publish)"
    case $'\n'"$needs"$'\n' in
        *$'\n'binaries$'\n'*) ;;
        *) printf '    release.yml: publish does not need binaries\n' >&2; return 1 ;;
    esac
    case $'\n'"$needs"$'\n' in
        *$'\n'manifest$'\n'*) ;;
        *) printf '    release.yml: publish does not need manifest\n' >&2; return 1 ;;
    esac
}

# unpinned_actions FILE prints every `uses:` not pinned to a full commit SHA
# with its version in a trailing comment. A workflow in this repository
# (./.github/workflows/...) is the same commit by definition.
unpinned_actions() {
    grep -nE '^[[:space:]]*(- )?uses:' "$1" | grep -vE 'uses: ([^@[:space:]]+@[0-9a-f]{40} # v[0-9]|\./\.github/workflows/[a-z-]+\.yml$)' || true
}

# The release jobs hold write tokens, so every action they run is pinned to a
# commit; a tag can be moved under them.
test_release_workflows_pin_every_action() {
    local wf
    for wf in release.yml auto-release.yml; do
        expect_equal "unpinned actions in $wf" "" "$(unpinned_actions "$REPO_DIR/.github/workflows/$wf")" || return 1
    done
    # The check itself catches a tag.
    printf '      - uses: actions/checkout@v7\n' >"$TMPDIR_TEST/tagged.yml"
    expect_equal "a tag is caught" "1:      - uses: actions/checkout@v7" "$(unpinned_actions "$TMPDIR_TEST/tagged.yml")"
}

# workflow_top_block FILE KEY prints the lines of the top-level block KEY,
# without blank lines and comments.
workflow_top_block() {
    awk -v key="$2:" '
        $0 == key { in_b = 1; next }
        in_b && /^[^ ]/ { exit }
        in_b && NF && !/^ *#/ { print }
    ' "$1"
}

# workflow_job FILE JOB prints JOB's lines.
workflow_job() {
    awk -v job="  $2:" '
        $0 == job { in_job = 1; next }
        in_job && /^  [^ ]/ { exit }
        in_job { print }
    ' "$1"
}

# write_permissions FILE [JOB] prints, sorted, the permissions granted at job
# level as "name: write": of JOB, or of every job.
write_permissions() {
    awk -v job="${2:+  $2:}" '
        job != "" && $0 == job { in_job = 1; next }
        job != "" && in_job && /^  [^ ]/ { in_job = 0 }
        job != "" && !in_job { next }
        /^    permissions:$/ { in_p = 1; next }
        in_p && /^      [a-z-]+: write$/ { sub(/^ +/, ""); print; next }
        in_p && !/^      / { in_p = 0 }
    ' "$1" | sort -u
}

# auto-release.yml acts only on a green CI run of a push to main: a pull
# request, a failed run or another branch never tags anything.
test_auto_release_runs_only_on_green_push_to_main_ci() {
    local auto="$REPO_DIR/.github/workflows/auto-release.yml" ci="$REPO_DIR/.github/workflows/ci.yml" ci_name on resolve
    ci_name="$(sed -n 's/^name: //p' "$ci")"
    on="$(workflow_top_block "$auto" on)"
    expect_equal "triggers" "$(printf '  workflow_run:\n    workflows: [%s]\n    types: [completed]' "$ci_name")" "$on" || return 1
    resolve="$(workflow_job "$auto" resolve)"
    local cond
    for cond in "github.event.workflow_run.conclusion == 'success' &&" \
        "github.event.workflow_run.event == 'push' &&" \
        "github.event.workflow_run.head_branch == 'main'" \
        "ref: \${{ github.event.workflow_run.head_sha }}"; do
        case "$resolve" in
            *"$cond"*) ;;
            *) printf '    auto-release.yml: resolve lacks %s\n' "$cond" >&2; return 1 ;;
        esac
    done
    expect_equal "release only when resolved" "    if: needs.resolve.outputs.release == 'true'" \
        "$(workflow_job "$auto" release | grep -E '^    if: ')"
}

# Before the tag: an existing tag or a commit that is no longer main's tip
# releases nothing; release-verify and the version order (against the parent)
# pass; then the tag is pushed and release.yml is called with it.
test_auto_release_checks_before_it_tags() {
    local auto="$REPO_DIR/.github/workflows/auto-release.yml" job pattern line last=0
    job="$(workflow_job "$auto" resolve)"
    while IFS= read -r pattern; do
        line="$(grep -nE -- "$pattern" <<<"$job" | cut -d: -f1)"
        [[ "$line" =~ ^[0-9]+$ ]] ||
            { printf '    auto-release.yml: resolve has %s lines matching %s\n' "$(grep -cE -- "$pattern" <<<"$job")" "$pattern" >&2; return 1; }
        [ "$line" -gt "$last" ] || { printf '    auto-release.yml: %s comes too early\n' "$pattern" >&2; return 1; }
        last="$line"
    done <<'EOF'
echo .*is already tagged
echo .*is no longer main's tip
run: make release-verify
git worktree add .* HEAD\^$
\./scripts/release-version-check\.sh
git tag -a
git push origin "refs/tags/
EOF
    run workflow_job "$auto" resolve || return 1
    expect_output "bot identity" 'git config user.name "github-actions[bot]"' || return 1
    run workflow_job "$auto" release || return 1
    expect_output "calls release.yml" "uses: ./.github/workflows/release.yml" || return 1
    expect_output "with the tag" "version: \${{ needs.resolve.outputs.tag }}"
}

# A called workflow runs with the caller's token: the release job grants
# exactly the write permissions release.yml's jobs ask for, and nothing else
# in auto-release.yml writes but the job that pushes the tag.
test_auto_release_grants_what_release_needs() {
    local auto="$REPO_DIR/.github/workflows/auto-release.yml" rel="$REPO_DIR/.github/workflows/release.yml"
    expect_equal "release job permissions" "$(write_permissions "$rel")" "$(write_permissions "$auto" release)" || return 1
    expect_equal "resolve job permissions" "contents: write" "$(write_permissions "$auto" resolve)" || return 1
    expect_equal "workflow default" "  contents: read" "$(workflow_top_block "$auto" permissions)" || return 1
    # The check itself catches a missing grant.
    awk '!/^      attestations: write$/' "$auto" >"$TMPDIR_TEST/auto.yml"
    [ "$(write_permissions "$rel")" != "$(write_permissions "$TMPDIR_TEST/auto.yml" release)" ] ||
        { printf '    a dropped grant went unnoticed\n' >&2; return 1; }
}

# release.yml runs on a tag push, a call from auto-release.yml and a manual
# run, each naming the tag; runs for one tag wait for each other.
test_release_workflow_accepts_call_and_dispatch() {
    local rel="$REPO_DIR/.github/workflows/release.yml" on trigger
    on="$(workflow_top_block "$rel" on)"
    for trigger in "  push:" "    tags: ['v*']" "  workflow_dispatch:" "  workflow_call:"; do
        grep -qxF -- "$trigger" <<<"$on" || { printf '    release.yml: no %s\n' "$trigger" >&2; return 1; }
    done
    expect_equal "a version input for dispatch and call" 2 "$(grep -cxF '      version:' <<<"$on")" || return 1
    expect_equal "concurrency on the tag" "  group: release-\${{ inputs.version || github.ref_name }}" \
        "$(workflow_top_block "$rel" concurrency | grep group:)"
}

# Only verify reads the triggering ref: every other job builds and publishes
# verify's commit. On a call or a manual run github.ref and github.sha name
# main, not the release.
test_release_jobs_use_the_resolved_release() {
    local rel="$REPO_DIR/.github/workflows/release.yml" job
    expect_equal "github.sha anywhere" "" "$(grep -n 'github\.sha' "$rel" | grep -v '^[0-9]*: *#' || true)" || return 1
    expect_equal "github.ref outside verify and concurrency" "" \
        "$(awk '/^  verify:$/ { v = 1; next } v && /^  [^ ]/ { v = 0 } !v && /github\.ref/ && !/^ *#/ && !/^  group: / { print NR": "$0 }' "$rel")" || return 1
    run workflow_job "$rel" verify || return 1
    expect_output "verify checks out the tag" "ref: refs/tags/\${{ inputs.version || github.ref_name }}" || return 1
    expect_output "verify resolves the tag" "TAG: \${{ inputs.version || github.ref_name }}" || return 1
    # Every other checkout is of verify's commit, and its job needs verify.
    expect_equal "checkouts not of verify's commit" "" "$(awk '
        /^  [a-z-]+:$/ { job = $1 }
        want { if ($0 !~ /^ +with:$/) { if ($0 !~ /ref: \$\{\{ needs\.verify\.outputs\.sha \}\}/) print job; want = 0 } }
        /uses: actions\/checkout@/ && job != "verify:" { want = 1 }
    ' "$rel")" || return 1
    for job in lint security test build scripts fips integration binaries; do
        grep -qE '^    needs: (verify|\[verify[],])' <<<"$(workflow_job "$rel" "$job")" ||
            { printf '    release.yml: %s does not need verify\n' "$job" >&2; return 1; }
    done
}

# verify decides once whether a release is latest -- every 0.x release, and
# from 1.0 on only a plain vX.Y.Z -- and the images and the GitHub release
# both follow that one output.
test_release_workflow_decides_latest_once() {
    local rel="$REPO_DIR/.github/workflows/release.yml"
    run workflow_job "$rel" verify || return 1
    expect_output "0.x is latest" "0.*) latest=true ;;" || return 1
    expect_output "a 1.x pre-release is not" "*-*) latest=false ;;" || return 1
    expect_output "a 1.x release is" "*) latest=true ;;" || return 1
    expect_output "latest is an output" "latest: \${{ steps.release.outputs.latest }}" || return 1
    run workflow_job "$rel" manifest || return 1
    expect_output "manifest reads latest" "LATEST: \${{ needs.verify.outputs.latest }}" || return 1
    # shellcheck disable=SC2016  # the workflow's own text
    expect_output ":X.Y and :latest only when latest" 'tags+=(-t "${IMAGE}:${core%.*}${SUFFIX}" -t "${IMAGE}:latest${SUFFIX}")' || return 1
    run workflow_job "$rel" publish || return 1
    expect_output "pre-release unless latest" "prerelease: \${{ needs.verify.outputs.latest != 'true' }}" || return 1
    expect_output "make_latest legacy when latest" "make_latest: \${{ needs.verify.outputs.latest == 'true' && 'legacy' || 'false' }}" || return 1
    expect_output "the published draft keeps it" "MAKE_LATEST: \${{ needs.verify.outputs.latest == 'true' && 'legacy' || 'false' }}" || return 1
    expect_equal "no other pre-release decision" "" "$(grep -n 'outputs.prerelease' "$rel" || true)"
}

# The latest decision itself, run as the shell the verify step runs: the case
# statement is lifted from release.yml, so the table tests what ships.
test_latest_decision_table() {
    local rel="$REPO_DIR/.github/workflows/release.yml" decide tag want
    decide="$(awk '/case "\$\{version\}" in/ { p = 1 } p { print } p && /esac/ { exit }' "$rel")"
    [ -n "$decide" ] || { printf '    release.yml: no latest decision found\n' >&2; return 1; }
    while read -r tag want; do
        expect_equal "latest for $tag" "$want" "$(version="${tag#v}" bash -c "$decide"$'\n''echo "$latest"')" || return 1
    done <<'EOF'
v0.2.1-alpha true
v0.3.0-rc.1 true
v0.3.0 true
v1.0.0-alpha false
v1.0.0-rc.2 false
v1.0.0 true
v2.3.4 true
EOF
}

# job_step FILE JOB PATTERN prints the steps of JOB, comments left out, that
# hold a line matching the awk regex PATTERN.
job_step() {
    workflow_job "$1" "$2" | awk -v pattern="$3" '
        function flush() { if (hit) printf "%s", step; step = ""; hit = 0 }
        /^ *#/ { next }
        /^      - / { flush(); in_step = 1 }
        in_step { step = step $0 "\n"; if ($0 ~ pattern) hit = 1 }
        END { flush() }
    '
}

# attests_everything RELEASE_YML: manifest attests the provenance of the image
# it pushed and publish that of the archives, plus their SBOM, all before the
# release exists. An attestation step is unconditional and may not be ignored.
attests_everything() {
    local rel="$1" version="\${{ needs.verify.outputs.version }}" job perm draft last
    expect_equal "manifest attests the image" "        with:
          subject-name: \${{ steps.manifest.outputs.name }}
          subject-digest: \${{ steps.manifest.outputs.digest }}
          push-to-registry: true" "$(job_step "$rel" manifest 'uses: actions/attest-build-provenance@' | tail -n +2)" || return 1
    expect_equal "publish attests the archives" "        with:
          subject-path: dist/go-netmon_*.tar.gz" "$(job_step "$rel" publish 'uses: actions/attest-build-provenance@' | tail -n +2)" || return 1
    expect_equal "publish attests the SBOM" "        with:
          subject-path: dist/go-netmon_*.tar.gz
          sbom-path: dist/go-netmon_${version}_sbom.cdx.json" "$(job_step "$rel" publish 'uses: actions/attest-sbom@' | tail -n +2)" || return 1
    for job in manifest publish; do
        for perm in "attestations: write" "id-token: write"; do
            case $'\n'"$(write_permissions "$rel" "$job")"$'\n' in
                *$'\n'"$perm"$'\n'*) ;;
                *) printf '    release.yml: %s lacks %s\n' "$job" "$perm" >&2; return 1 ;;
            esac
        done
    done
    last="$(workflow_job "$rel" publish | awk '/uses: actions\/attest-/ { n = NR } END { print n + 0 }')"
    draft="$(workflow_job "$rel" publish | awk '/uses: softprops\/action-gh-release@/ { print NR }')"
    [ "$last" -lt "${draft:-0}" ] || { printf '    release.yml: publish attests after it creates the release\n' >&2; return 1; }
}

test_release_workflow_attests_everything_it_publishes() {
    local rel="$REPO_DIR/.github/workflows/release.yml" job action
    expect_success "release.yml attestations" attests_everything "$rel" || return 1
    # The check itself catches each step deleted, and one made optional.
    while read -r job action; do
        awk -v job="  $job:" -v action="uses: actions/$action@" '
            /^  [^ ]/ { in_job = ($0 == job) }
            /^      - / { drop = in_job && index($0, action) }
            /^ *$/ { drop = 0 }
            !drop { print }
        ' "$rel" >"$TMPDIR_TEST/dropped.yml"
        expect_failure "$job without $action" attests_everything "$TMPDIR_TEST/dropped.yml" || return 1
        expect_output "$job without $action" "$job attests" || return 1
    done <<'EOF'
manifest attest-build-provenance
publish attest-build-provenance
publish attest-sbom
EOF
    awk '{ print } /uses: actions\/attest-/ { print "        continue-on-error: true" }' "$rel" >"$TMPDIR_TEST/optional.yml"
    expect_failure "attestations that may fail" attests_everything "$TMPDIR_TEST/optional.yml" || return 1
    awk '!/^      attestations: write$/' "$rel" >"$TMPDIR_TEST/no-perm.yml"
    expect_failure "no attestations permission" attests_everything "$TMPDIR_TEST/no-perm.yml" || return 1
    expect_output "no attestations permission" "lacks attestations: write"
}

# matrix_entry FILE JOB KEY VALUE prints the matrix include entry of JOB that
# starts "- KEY: VALUE", one "key: value" per line, comments left out.
matrix_entry() {
    workflow_job "$1" "$2" | awk -v first="          - $3: $4" '
        /^ *#/ { next }
        $0 == first { in_e = 1; next }
        in_e && !/^            [^ ]/ { exit }
        in_e { sub(/^ +/, ""); print }
    '
}

# builds_every_image RELEASE_YML: both images, standard and FIPS, are built
# for amd64 and arm64, each leg for its own architecture, and manifest joins
# the digests of exactly those legs under the plain and -fips tags.
builds_every_image() {
    local rel="$1" job axis want key value entry n
    for job in image manifest; do
        want='        repository: [go-netmon, go-netmon-webui]
        variant: [std, fips]'
        [ "$job" = manifest ] || want+='
        arch: [amd64, arm64]'
        axis="$(workflow_job "$rel" "$job" | awk '/^        [a-z]+: \[/ { print }')"
        expect_equal "$job matrix" "$want" "$axis" || return 1
        expect_equal "$job matrix excludes nothing" "" "$(workflow_job "$rel" "$job" | grep -E '^        exclude:' || true)" || return 1
    done
    while IFS='|' read -r job key value entry; do
        case $'\n'"$(matrix_entry "$rel" "$job" "$key" "$value")"$'\n' in
            *$'\n'"$entry"$'\n'*) ;;
            *) printf '    release.yml: %s %s=%s lacks %s\n' "$job" "$key" "$value" "$entry" >&2; return 1 ;;
        esac
    done <<'EOF'
image|repository|go-netmon|dockerfile: Dockerfile
image|repository|go-netmon-webui|dockerfile: Dockerfile.webui
image|variant|std|fips: '0'
image|variant|fips|fips: '1'
image|arch|amd64|runner: ubuntu-latest
image|arch|arm64|runner: ubuntu-24.04-arm
manifest|variant|std|suffix: ''
manifest|variant|fips|suffix: '-fips'
EOF
    # The scanned build and the pushed one both follow the matrix.
    for want in "platforms: linux/\${{ matrix.arch }}" "file: \${{ matrix.dockerfile }}" "FIPS=\${{ matrix.fips }}"; do
        n="$(job_step "$rel" image 'uses: docker/build-push-action@' | grep -cF -- "$want" || true)"
        expect_equal "image builds with $want" 2 "$n" || return 1
    done
    run job_step "$rel" image 'uses: actions/upload-artifact@' || return 1
    expect_output "a digest per leg" "name: digest-\${{ matrix.repository }}-\${{ matrix.variant }}-\${{ matrix.arch }}" || return 1
    expect_output "a leg without a digest fails" "if-no-files-found: error" || return 1
    run job_step "$rel" manifest 'uses: actions/download-artifact@' || return 1
    expect_output "manifest joins its own digests" "pattern: digest-\${{ matrix.repository }}-\${{ matrix.variant }}-*" || return 1
    run job_step "$rel" manifest 'id: manifest' || return 1
    # shellcheck disable=SC2016  # the workflow's own text
    expect_output "manifest needs both digests" '[ "${#refs[@]}" -eq 2 ] ||'
}

test_release_workflow_builds_every_image_for_both_architectures() {
    local rel="$REPO_DIR/.github/workflows/release.yml" from to needle
    expect_success "release.yml images" builds_every_image "$rel" || return 1
    # The check itself catches a lost architecture, variant or image, and a leg that builds the wrong one.
    while IFS='|' read -r from to needle; do
        FROM="$from" TO="$to" awk '
            { i = index($0, ENVIRON["FROM"]) }
            i { $0 = substr($0, 1, i - 1) ENVIRON["TO"] substr($0, i + length(ENVIRON["FROM"])) }
            { print }
        ' "$rel" >"$TMPDIR_TEST/images.yml"
        expect_failure "$from -> $to" builds_every_image "$TMPDIR_TEST/images.yml" || return 1
        expect_output "$from -> $to" "$needle" || return 1
    done <<'EOF'
arch: [amd64, arm64]|arch: [amd64, amd64]|image matrix
variant: [std, fips]|variant: [std]|image matrix
repository: [go-netmon, go-netmon-webui]|repository: [go-netmon]|image matrix
platforms: linux/${{ matrix.arch }}|platforms: linux/amd64|image builds with platforms
dockerfile: Dockerfile.webui|dockerfile: Dockerfile|lacks dockerfile: Dockerfile.webui
fips: '1'|fips: '0'|lacks fips: '1'
runner: ubuntu-24.04-arm|runner: ubuntu-latest|lacks runner: ubuntu-24.04-arm
suffix: '-fips'|suffix: ''|lacks suffix: '-fips'
EOF
}

# --- release artifacts --------------------------------------------------------

# make -n prints a recipe without running it; a recursive $(MAKE) still
# recurses, so release-build-fips shows the recipe it hands down.
test_release_build_builds_the_five_binaries_pure_go() {
    expect_success "make -n release-build" make -n -C "$REPO_DIR" --no-print-directory release-build VERSION=v1.2.3 || return 1
    expect_output "all five binaries" "for cmd in go-netmon webui netmon netmon-backup mib-importer;" || return 1
    expect_output "pure Go" "CGO_ENABLED=0 GOOS=linux" || return 1
    expect_output "the toolchain's own module" "GOFIPS140=latest " || return 1
    expect_output "trimmed paths" "go build -trimpath" || return 1
    expect_output "stamped" "-X main.version=v1.2.3" || return 1
    expect_output "both architectures" "for arch in amd64 arm64;" || return 1
    # shellcheck disable=SC2016  # the recipe's own text, printed unexpanded by make -n
    expect_output "archive name" 'name="go-netmon_1.2.3_linux_${arch}"' || return 1
    expect_output "license and units" "cp LICENSE README.md config.example.yaml" || return 1
    case "$OUT" in
        *check-oid*) printf '    FAIL: release-build ships check-oid\n' >&2; return 1 ;;
        *"-tags fips"*) printf '    FAIL: the standard build carries -tags fips\n' >&2; return 1 ;;
    esac
}

test_release_build_fips_names_and_tags_the_fips_variant() {
    expect_success "make -n release-build-fips" make -n -C "$REPO_DIR" --no-print-directory release-build-fips VERSION=1.2.3 || return 1
    expect_output "fips tag" "go build -trimpath -tags fips" || return 1
    expect_output "fips module" "GOFIPS140=v1.26.0 " || return 1
    # shellcheck disable=SC2016  # the recipe's own text, printed unexpanded by make -n
    expect_output "fips archive name" 'name="go-netmon_1.2.3_linux_${arch}_fips"'
}

# go_binary FILE MODULE builds a small program with GOFIPS140=MODULE.
go_binary() {
    local src="$TMPDIR_TEST/hello"
    mkdir -p "$src"
    printf 'module hello\n\ngo 1.24\n' >"$src/go.mod"
    printf 'package main\n\nfunc main() {}\n' >"$src/main.go"
    (cd "$src" && CGO_ENABLED=0 GOWORK=off GOFLAGS='' GOFIPS140="$2" go build -o "$1" .)
}

# archive DIST NAME BINARY packs BINARY as NAME.tar.gz, beside a file that is no binary.
archive() {
    local stage="$TMPDIR_TEST/stage"
    mkdir -p "$1" "$stage/$2"
    cp "$3" "$stage/$2/netmon"
    echo text >"$stage/$2/LICENSE"
    chmod 0644 "$stage/$2/LICENSE"
    tar -czf "$1/$2.tar.gz" -C "$stage" "$2"
}

# check_modules DIST runs release-check-modules on the archives in DIST.
check_modules() {
    make -C "$REPO_DIR" --no-print-directory release-check-modules VERSION=v9.9.9 DIST_DIR="$1"
}

# The names are what the go command in use records, so a toolchain that
# records another name for v1.26.0 fails here and not in a release.
test_release_check_modules_refuses_another_module() {
    local dist="$TMPDIR_TEST/module-dist" bin="$TMPDIR_TEST/module-bin" module arch second
    local fips=go-netmon_9.9.9_linux_arm64_fips std=go-netmon_9.9.9_linux_arm64
    mkdir -p "$bin"
    for module in off latest v1.0.0 v1.26.0; do
        go_binary "$bin/$module" "$module" || return 1
    done
    expect_failure "no archives" check_modules "$dist" || return 1
    for arch in amd64 arm64; do
        archive "$dist" "go-netmon_9.9.9_linux_$arch" "$bin/latest"
        archive "$dist" "go-netmon_9.9.9_linux_${arch}_fips" "$bin/v1.26.0"
    done
    expect_success "the right modules" check_modules "$dist" || return 1

    archive "$dist" "$fips" "$bin/v1.0.0"
    expect_failure "a FIPS binary with v1.0.0" check_modules "$dist" || return 1
    expect_output "a FIPS binary with v1.0.0" "$fips.tar.gz: netmon: records GOFIPS140=v1.0.0-" || return 1
    expect_output "a FIPS binary with v1.0.0" "want GOFIPS140=v1.26.0-" || return 1
    archive "$dist" "$fips" "$bin/latest"
    expect_failure "a FIPS binary with latest" check_modules "$dist" || return 1
    expect_output "a FIPS binary with latest" "$fips.tar.gz: netmon: records GOFIPS140=latest, want GOFIPS140=v1.26.0-" || return 1
    archive "$dist" "$fips" "$bin/off"
    expect_failure "a FIPS binary without the setting" check_modules "$dist" || return 1
    expect_output "a FIPS binary without the setting" "$fips.tar.gz: netmon: records GOFIPS140=(not set), want" || return 1
    archive "$dist" "$fips" "$bin/v1.26.0"

    archive "$dist" "$std" "$bin/v1.26.0"
    expect_failure "a standard binary with v1.26.0" check_modules "$dist" || return 1
    expect_output "a standard binary with v1.26.0" "$std.tar.gz: netmon: records GOFIPS140=v1.26.0-" || return 1
    expect_output "a standard binary with v1.26.0" "want GOFIPS140=latest" || return 1
    archive "$dist" "$std" "$bin/off"
    expect_failure "a standard binary without the setting" check_modules "$dist" || return 1
    expect_output "a standard binary without the setting" "$std.tar.gz: netmon: records GOFIPS140=(not set), want GOFIPS140=latest" || return 1
    archive "$dist" "$std" "$REPO_DIR/scripts/release.sh"
    expect_failure "an executable that is no Go binary" check_modules "$dist" || return 1
    expect_output "an executable that is no Go binary" "$std.tar.gz: netmon: no Go build information" || return 1

    # A second binary that only group and others may execute is checked too, whatever the umask.
    second="$TMPDIR_TEST/stage/$std/netmon-webui"
    cp "$bin/v1.0.0" "$second"
    chmod 0655 "$second"
    archive "$dist" "$std" "$bin/latest"
    expect_failure "a second binary of mode 0655" check_modules "$dist" || return 1
    expect_output "a second binary of mode 0655" "$std.tar.gz: netmon-webui: records GOFIPS140=v1.0.0-" || return 1
    (umask 077 && expect_failure "mode 0655 under umask 077" check_modules "$dist") || return 1
    rm -f -- "${second:?}"

    archive "$dist" "$std" "$bin/latest"
    expect_success "the right modules again" check_modules "$dist"
}

# The image builds check their binaries before the image exists, and a FIPS
# build is made and tested with one module version, named in three files.
test_every_build_names_the_same_module() {
    local file job
    for file in Dockerfile Dockerfile.webui; do
        # shellcheck disable=SC2016  # the Dockerfile's own text
        expect_equal "$file checks its binaries" 1 "$(grep -cxF '    make check-build-module FIPS="$FIPS"' "$REPO_DIR/$file" || true)" || return 1
        expect_equal "$file builds the standard image with latest" 1 "$(grep -c '^RUN .* GOFIPS140=latest ' "$REPO_DIR/$file" || true)" || return 1
    done
    expect_success "make -n check-build-module" make -n -C "$REPO_DIR" --no-print-directory check-build-module || return 1
    expect_output "standard module" "check-fips-module.sh latest " || return 1
    expect_success "make -n check-build-module FIPS=1" make -n -C "$REPO_DIR" --no-print-directory check-build-module FIPS=1 || return 1
    expect_output "fips module" "check-fips-module.sh v1.26.0-" || return 1
    for file in ci release; do
        run workflow_job "$REPO_DIR/.github/workflows/$file.yml" fips || return 1
        expect_output "$file.yml tests both modules" "module: [v1.26.0, latest]" || return 1
        expect_output "$file.yml uses the matrix" "GOFIPS140: \${{ matrix.module }}" || return 1
        expect_output "$file.yml enforces" "GODEBUG: fips140=only" || return 1
    done
    # No image tag and no release before the archives passed their check.
    for job in manifest publish; do
        case $'\n'"$(workflow_needs "$REPO_DIR/.github/workflows/release.yml" "$job")"$'\n' in
            *$'\n'binaries$'\n'*) ;;
            *) printf '    release.yml: %s does not need binaries\n' "$job" >&2; return 1 ;;
        esac
    done
}

test_release_checksums_refuses_missing_assets() {
    local dist="$TMPDIR_TEST/dist"
    mkdir -p "$dist"
    expect_failure "no assets" make -C "$REPO_DIR" --no-print-directory release-checksums VERSION=9.9.9 DIST_DIR="$dist" || return 1
    expect_equal "no SHA256SUMS written" "" "$(ls "$dist")" || return 1
    echo a >"$dist/go-netmon_9.9.9_linux_amd64.tar.gz"
    echo b >"$dist/go-netmon_9.9.9_sbom.cdx.json"
    expect_success "assets present" make -C "$REPO_DIR" --no-print-directory release-checksums VERSION=9.9.9 DIST_DIR="$dist" || return 1
    expect_success "checksums verify" bash -c "cd '$dist' && sha256sum -c SHA256SUMS"
}

# The recipe itself, with a stub for the generator: the SBOM lands under the
# name release-checksums and release.yml look for, and a generator that fails
# fails the target. The generator is a pinned cyclonedx-gomod.
test_release_sbom_writes_the_asset_the_release_expects() {
    local dist="$TMPDIR_TEST/sbom-dist" stub="$TMPDIR_TEST/gomod" rel="$REPO_DIR/.github/workflows/release.yml" runs
    # shellcheck disable=SC2016  # the stub's own text
    printf '#!/bin/sh\necho "$*" >"%s/gomod.args"\nwhile [ $# -gt 1 ]; do [ "$1" = -output ] && echo "{}" >"$2"; shift; done\n' "$TMPDIR_TEST" >"$stub"
    chmod +x "$stub"
    expect_success "release-sbom" make -C "$REPO_DIR" --no-print-directory release-sbom VERSION=v9.9.9 DIST_DIR="$dist" CYCLONEDX_GOMOD="$stub" || return 1
    expect_equal "the generator's arguments" "mod -licenses -json -output $dist/go-netmon_9.9.9_sbom.cdx.json" "$(cat "$TMPDIR_TEST/gomod.args")" || return 1
    expect_equal "the SBOM asset" "go-netmon_9.9.9_sbom.cdx.json" "$(ls "$dist")" || return 1
    echo a >"$dist/go-netmon_9.9.9_linux_amd64.tar.gz"
    expect_success "release-checksums takes it" make -C "$REPO_DIR" --no-print-directory release-checksums VERSION=v9.9.9 DIST_DIR="$dist" || return 1
    expect_output "SHA256SUMS lists the SBOM" "  go-netmon_9.9.9_sbom.cdx.json" || return 1
    expect_failure "a failing generator" make -C "$REPO_DIR" --no-print-directory release-sbom VERSION=v9.9.9 DIST_DIR="$dist" CYCLONEDX_GOMOD=false || return 1

    expect_success "make -n release-sbom" env -u CYCLONEDX_GOMOD make -n -C "$REPO_DIR" --no-print-directory release-sbom VERSION=9.9.9 || return 1
    [[ "$OUT" =~ cyclonedx-gomod/cmd/cyclonedx-gomod@v[0-9]+\.[0-9]+\.[0-9]+\ mod\  ]] ||
        { printf '    the SBOM generator is not pinned to a version:\n%s\n' "$OUT" >&2; return 1; }

    # release.yml writes it before the checksums that must cover it.
    runs="$(workflow_job "$rel" binaries | awk '$1 == "make" { print $2 }')"
    expect_equal "release.yml builds, in order" "$(printf '%s\n' release-build release-build-fips release-check-modules release-sbom release-checksums)" "$runs"
}

# --- Makefile entry points --------------------------------------------------

# A value is data: make must not expand it and the shell must not run it.
test_make_entry_points_treat_values_as_data() {
    local marker="$TMPDIR_TEST/pwned" target var
    while read -r target var; do
        rm -f "$marker"
        run make -C "$REPO_DIR" --no-print-directory "$target" "$var=\$(shell touch $marker)" || true
        [ ! -e "$marker" ] || { printf '    FAIL: make %s %s expanded its value\n' "$target" "$var" >&2; return 1; }
        run make -C "$REPO_DIR" --no-print-directory "$target" "$var=v0.1.4\`touch $marker\`" || true
        [ ! -e "$marker" ] || { printf '    FAIL: make %s %s ran its value\n' "$target" "$var" >&2; return 1; }
    done <<'EOF'
release VERSION
release-candidate VERSION
release-alpha VERSION
release-notes TAG
release-verify TAG
EOF
}

# --- runner ---------------------------------------------------------------

main() {
    local filter="${1:-}"

    TMPDIR_TEST="$(mktemp -d)"
    trap 'rm -rf "$TMPDIR_TEST"' EXIT INT TERM

    # Scratch repositories get a known identity and no signing, whatever the
    # host's git configuration says.
    export GIT_CONFIG_NOSYSTEM=1
    export GIT_CONFIG_GLOBAL="$TMPDIR_TEST/gitconfig"
    git config --file "$GIT_CONFIG_GLOBAL" user.name "release tests"
    git config --file "$GIT_CONFIG_GLOBAL" user.email "release-tests@example.invalid"
    git config --file "$GIT_CONFIG_GLOBAL" init.defaultBranch main
    git config --file "$GIT_CONFIG_GLOBAL" commit.gpgsign false
    git config --file "$GIT_CONFIG_GLOBAL" tag.gpgSign false
    # The targets' own VERSION, DRY_RUN or RELEASE_* in the caller's
    # environment would change what is tested.
    unset VERSION DRY_RUN TAG RELEASE_VERSION RELEASE_REMOTE RELEASE_GIT

    local tests
    mapfile -t tests < <(declare -F | awk '{print $3}' | grep '^test_' | sort)

    for t in "${tests[@]}"; do
        if [ -n "$filter" ] && [[ "$t" != *"$filter"* ]]; then
            continue
        fi
        printf '  %s\n' "$t"
        if ( "$t" ); then
            PASS=$((PASS + 1))
        else
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$t")
        fi
    done

    printf '\nrelease scripts: %d passed, %d failed\n' "$PASS" "$FAIL"
    if [ "$FAIL" -gt 0 ]; then
        printf 'failed:\n'
        printf '  %s\n' "${FAILED_TESTS[@]}"
        return 1
    fi
}

main "$@"
