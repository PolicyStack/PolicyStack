#!/usr/bin/env bash
# Renders every fleet file whose output can change, before and after the PR, and writes a comment
# body summarising what changes per cluster, install/ included for each hub file at its
# installRevision. Run from the PR merge commit (HEAD^1 is the base tip).
#
# Env: DEFAULT_BRANCH, RUN_URL, RUNNER_TEMP, GITHUB_OUTPUT, GITHUB_STEP_SUMMARY.
# Writes $RUNNER_TEMP/render-diff/{body.md,render-diff.patch} and sets changed=true|false.
set -euo pipefail

base=$(git rev-parse HEAD^1) merge=$(git rev-parse HEAD)
# Upstream builds the validator into tools/validator/bin; a copy runs the one mise.toml pins.
bin=$PWD/tools/validator/bin/policystack-validator
[ -x "$bin" ] || bin=$(command -v policystack-validator)
work=$RUNNER_TEMP/render-diff
rm -rf "$work" && git worktree prune && mkdir -p "$work/before" "$work/after" "$work/details"

# fleet <commit>: fleet file paths at commit
fleet() { git ls-tree --name-only "$1" -- fleet/ fleet/hubs/ | grep '\.yaml$' || true; }
# resolve <commit> <revision>: the commit Argo CD renders for revision when the default branch is at
# commit, as POLICY052 resolves it.
resolve() { "$bin" resolve-revision --branch "$DEFAULT_BRANCH" --at "$1" -- "$2" 2>/dev/null; }
# finish <changed> [<summary when unchanged>]
finish() {
  echo "changed=$1" >> "$GITHUB_OUTPUT"
  if [ "$1" = false ]; then echo "$2" >> "$GITHUB_STEP_SUMMARY"; exit 0; fi
  cat "$work/body.md" >> "$GITHUB_STEP_SUMMARY"
  eof=EOF_$(openssl rand -hex 16) # the body holds PR content: no guessable delimiter
  { echo "body<<$eof"; cat "$work/body.md"; echo "$eof"; } >> "$GITHUB_OUTPUT"
  exit 0
}

# Per <side>/<fleet file without fleet/ and .yaml>: blob, revision, the commit it renders (- if the
# revision does not resolve) and, when the validator cannot load that commit, its exit code.
declare -A blob=() rev=() sha=() broken=() irev=() itree=()
for side in before after; do
  at=$base
  [ "$side" = before ] || at=$merge
  for f in $(fleet "$at"); do
    k=$side/${f#fleet/} k=${k%.yaml}
    blob[$k]=$(git rev-parse "$at:$f")
    rev[$k]=$(git cat-file blob "${blob[$k]}" | yq '.revision | select(tag == "!!str")' - 2>/dev/null) || rev[$k]=
    sha[$k]=$(resolve "$at" "${rev[$k]}") || sha[$k]=-
    # Hub files: the install/ tree the hub's policystack Application renders, - when installRevision
    # does not resolve to a commit with install/.
    [[ $k == */hubs/* ]] || continue
    irev[$k]=$(git cat-file blob "${blob[$k]}" | yq '.installRevision // "HEAD" | select(tag == "!!str")' - 2>/dev/null) || irev[$k]=
    isha=$(resolve "$at" "${irev[$k]}") && itree[$k]=$(git rev-parse -q --verify "$isha:install") || itree[$k]=-
  done
done

# Clusters whose file or rendered commit differs. One fixtures dir per side and commit.
declare -A clusters=()
for k in "${!blob[@]}"; do
  c=${k#*/} side=${k%%/*} other=after
  [ "$side" = before ] || other=before
  [ "${sha[$k]} ${blob[$k]} ${itree[$k]:-}" != "${sha[$other/$c]:-} ${blob[$other/$c]:-} ${itree[$other/$c]:-}" ] || continue
  clusters[$c]=1
  [ "${sha[$k]}" != - ] || continue
  mkdir -p "$work/fleet/$side/${sha[$k]}/hubs"
  git cat-file blob "${blob[$k]}" > "$work/fleet/$side/${sha[$k]}/$c.yaml"
done
[ ${#clusters[@]} -gt 0 ] || finish false "No cluster's rendered Policies change."

# One worktree per commit, shared by both sides.
for group in "$work"/fleet/*/*; do
  [ -d "$group" ] || continue
  side=$(basename "$(dirname "$group")") c=$(basename "$group")
  [ -d "$work/tree/$c" ] || git worktree add -q --detach "$work/tree/$c" "$c"
  echo "::group::Render $side at ${c:0:7}"
  # Exit 1 is a failed render, written into the render as # RENDER000 comments. Above 1 the
  # validator could not load the tree at all.
  rc=0
  "$bin" --repo-root "$work/tree/$c" --fixtures-dir "$group" --only RENDER000 --render-dir "$work/$side" || rc=$?
  echo "::endgroup::"
  if [ "$rc" -gt 1 ]; then
    for f in "$group"/*.yaml "$group"/hubs/*.yaml; do
      rel=${f#"$group"/}
      [ ! -f "$f" ] || broken[$side/${rel%.yaml}]=$rc
    done
  fi
done

# install/ for each hub whose tree differs, as its policystack Application renders it. gitRepo is a
# placeholder: the hub's own, set at bootstrap, is the same on both sides.
for k in "${!itree[@]}"; do
  c=${k#*/} side=${k%%/*} other=after
  [ "$side" = before ] || other=before
  [ "${itree[$k]}" != - ] && [ "${itree[$other/$c]:-}" != - ] && [ "${itree[$k]}" != "${itree[$other/$c]:-}" ] || continue
  t=$work/install/${itree[$k]}
  [ -d "$t" ] || { mkdir -p "$t" && git archive "${itree[$k]}" | tar -x -C "$t"; }
  mkdir -p "$work/$side/$c"
  helm template policystack "$t" --namespace openshift-gitops --set-string hubName="${c#hubs/}" \
    --set-string gitRepo=https://example.invalid/r.git > "$work/$side/$c/_install.yaml" 2> "$work/helm.err" ||
    sed 's/^/# RENDER000 /' "$work/helm.err" > "$work/$side/$c/_install.yaml"
done

cd "$work"
# gd <before> <after>: the patch, with paths relative to the side
gd() {
  { git -c core.quotePath=false diff --no-index --no-renames --no-color --no-ext-diff --no-prefix "$@" || [ $? = 1 ]; } |
    sed -E -e '/^diff --git /s# (before|after)/# #g' -e 's#^(---|\+\+\+) (before|after)/#\1 #'
}
# objects <file>: one {k: kind/name, v: object} per line
objects() { [ ! -f "$1" ] || yq -o=json -I=0 'select(.kind != null) | {"k": .kind + "/" + .metadata.name, "v": .}' "$1"; }
# counts <before> <after>: e.g. "1 Policy changed, 2 Placements added", objects keyed by kind and name
counts() {
  jq -rn --slurpfile b <(objects "$1") --slurpfile a <(objects "$2") '
    def byKey: map({(.k): .v}) | add // {};
    def plural: if endswith("y") then .[:-1] + "ies" else . + "s" end;
    def kinds($verb): group_by(split("/")[0])
      | map((.[0] | split("/")[0]) as $kind | "\(length) \(if length > 1 then ($kind | plural) else $kind end) \($verb)");
    ($b | byKey) as $b | ($a | byKey) as $a |
    ([$a | keys[] | select($b[.] == null)] | kinds("added"))
      + ([$b | keys[] | select($a[.] == null)] | kinds("removed"))
      + ([$a | keys[] | select($b[.] != null and $b[.] != $a[.])] | kinds("changed"))
    | join(", ")'
}
# removed <before> <after>: the names of the Policies before has and after lacks, as `a`, `b`. ACM
# names are immutable, so a renamed Policy is deleted and recreated and loses its compliance history.
removed() {
  jq -rn --slurpfile b <(objects "$1") --slurpfile a <(objects "$2") '
    ($a | map(.k)) as $ak
    | [$b[].k | select(startswith("Policy/") and (. as $k | $ak | index($k) | not)) | "`" + ltrimstr("Policy/") + "`"]
    | join(", ")'
}
# total <dir>: "6 elements, 21 objects", without install/: the bootstrap applies it and nothing
# deletes it
total() { echo "$(find "$1" -name '*.yaml' ! -name '_*' | wc -l) elements, $(find "$1" -name '*.yaml' ! -name '_*' -exec cat {} + | yq -N 'select(.kind != null) | .kind' | wc -l) objects"; }
# name <cluster> <open> <close>: the cluster's name in code delimiters, hubs marked
name() { case $1 in hubs/*) echo "$2${1#hubs/}$3 (hub)" ;; *) echo "$2$1$3" ;; esac; }
# r <side/cluster>: the revision for markdown, without characters that break a table or code span
r() {
  local s=${2-${rev[$1]:-}}
  [ -n "$s" ] || { echo "(none)"; return; }
  s=${s//|/"\\|"} s=${s//\`/} s=${s//</"&lt;"}
  echo "\`${s//$'\n'/ }\`"
}
# file <path>: path, or /dev/null when the element does not render on that side
file() { if [ -f "$1" ]; then echo "$1"; else echo /dev/null; fi; }

gd before after > render-diff.patch
rows=() warnings=()
declare -A state=()
for c in $(printf '%s\n' "${!clusters[@]}" | sort); do
  b=before/$c a=after/$c d=details/${c//\//_}
  mkdir -p "$b" "$a"
  # A side is absent, bad (does not resolve or cannot be loaded) or rendered.
  for side in before after; do
    if [ -z "${blob[$side/$c]:-}" ]; then state[$side]=absent
    elif [ "${sha[$side/$c]}" = - ] || [ -n "${broken[$side/$c]:-}" ]; then state[$side]=bad
    else state[$side]=ok; fi
  done
  if [ "${state[after]}" = bad ]; then
    if [ "${sha[$a]}" = - ]; then
      warnings+=("$(name "$c" '`' '`') pins $(r "$a"), which is not a tag, branch or commit. Merging stops Argo CD from generating Applications for every cluster until it is fixed.")
    else
      warnings+=("$(name "$c" '`' '`'): the validator cannot load $(r "$a") (exit ${broken[$a]}), see the job log.")
    fi
    continue
  fi
  [ "${itree[$a]:-}" != - ] ||
    warnings+=("$(name "$c" '`' '`') sets installRevision $(r "$a" "${irev[$a]}"), which is not a commit with \`install/\`. Argo CD can't sync the hub's \`policystack\` Application until it is fixed.")
  changes=()
  case ${state[before]}/${state[after]} in
    absent/ok | bad/ok) revision="new at $(r "$a")" changes=("$(total "$a") added") ;;
    ok/absent) revision="removed, was $(r "$b")" changes=("$(total "$b") removed") ;;
    bad/absent) continue ;;
    ok/ok)
      revision=$(r "$a")
      [ "${rev[$b]}" = "${rev[$a]}" ] || revision="$(r "$b") → $(r "$a")"
      [ "${irev[$b]:-}" = "${irev[$a]:-}" ] || changes+=("installRevision $(r "$b" "${irev[$b]}") → $(r "$a" "${irev[$a]}")")
      for el in $(for f in "$b"/*.yaml "$a"/*.yaml; do [ -e "$f" ] && echo "${f##*/}"; done | sort -u); do
        ! cmp -s "$b/$el" "$a/$el" || continue
        label=${el%.yaml} label=${label/#_install/install\/}
        if grep -q '^# RENDER000' "$a/$el" 2>/dev/null; then
          changes+=("$label: **render failed**")
          # shellcheck disable=SC2016 # literal Markdown fences
          printf '%s: render failed\n````\n%s\n````\n\n' "$label" "$(sed 's/^# //' "$a/$el")" >> "$d"
          continue
        fi
        if grep -q '^# RENDER000' "$b/$el" 2>/dev/null; then
          changes+=("$label: render fixed")
          continue
        fi
        n=$(counts "$b/$el" "$a/$el")
        [ -n "$n" ] || continue
        changes+=("$label: $n")
        gone=$(removed "$b/$el" "$a/$el")
        [ -z "$gone" ] || changes+=("$label: removes Policy $gone")
        { echo '````diff'; gd "$(file "$b/$el")" "$(file "$a/$el")" | sed -E '/^(diff --git|index|new file|deleted file) /d'; printf '````\n\n'; } >> "$d"
      done
      ;;
  esac
  [ ${#changes[@]} -gt 0 ] || continue
  rows+=("| $(name "$c" '`' '`') | $revision | $(printf '%s<br>' "${changes[@]}" | sed 's/<br>$//') |")
done
[ $((${#rows[@]} + ${#warnings[@]})) -gt 0 ] || finish false "No cluster's rendered Policies change."

{
  if [ ${#rows[@]} -gt 0 ]; then echo "### Fleet render: ${#rows[@]} cluster(s) change"; else echo "### Fleet render: no cluster changes"; fi
  echo
  for w in "${warnings[@]}"; do printf '> [!WARNING]\n> %s\n\n' "$w"; done
  if [ ${#rows[@]} -gt 0 ]; then
    echo "| Cluster | Revision | Changes |"
    echo "|---|---|---|"
    printf '%s\n' "${rows[@]}"
    echo
  fi
} > body.md
# One collapsed block per cluster, cut to stay under GitHub's 65536-character comment limit.
budget=60000 left=()
for c in $(printf '%s\n' "${!clusters[@]}" | sort); do
  d=details/${c//\//_}
  [ -s "$d" ] || continue
  room=$((budget - $(wc -c < body.md) - 200))
  if [ "$room" -lt 2000 ]; then left+=("$c"); continue; fi
  {
    printf '<details><summary>%s</summary>\n\n' "$(name "$c" '<code>' '</code>')"
    if [ "$(wc -c < "$d")" -le "$room" ]; then
      cat "$d"
    else
      kept=$(head -c "$room" "$d" | sed '$d')
      printf '%s\n... cut, see the full patch\n' "$kept"
      # Close the fence the cut left open.
      [ $(($(grep -c '^````' <<< "$kept") % 2)) = 0 ] || printf '````\n'
      echo
    fi
    printf '</details>\n\n'
  } >> body.md
done
[ ${#left[@]} -eq 0 ] || echo "Left out for length: ${left[*]}." >> body.md
echo "Rendered at each fleet file's \`revision\`, and \`install/\` at each hub's \`installRevision\`, before → after this PR. [Full patch]($RUN_URL#artifacts)" >> body.md
finish true
