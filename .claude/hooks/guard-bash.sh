#!/usr/bin/env bash
# PreToolUse hook for the Bash tool. Reads the hook JSON on stdin and denies
# commands that skip the gates or change main by another route:
#   git commit/push --no-verify (and commit -n)
#   git push to main, or a bare push while the current branch is main
#   git push --force/-f/--force-with-lease/+refspec to anything but the
#     current branch; --all and --mirror pushes
#   gh pr merge
#   gh api writes (PUT, POST, PATCH, DELETE, or -f/-F fields) to contents/ or git/refs
# The command is split into words the way a shell does (quotes and backslashes
# honoured), so a quoted argument cannot fake or hide a match. Commands chained
# with ; & | newline, grouped with ( ), substituted with $( ) or backticks, or
# passed to bash -c / sh -c / eval are checked part by part. Where the match is
# uncertain it denies. Input it cannot parse is denied.
# A denial prints the PreToolUse decision JSON and exits 0; an allowed command
# prints nothing.
set -o pipefail

# Built from a character code so the patterns below hold no dollar sign in single quotes.
dollar_paren=$'\x24('
backslash=$'\\'

deny() {
  # Reasons are fixed text without quotes or backslashes, so they need no escaping.
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}\n' "${1}"
  exit 0
}

input=$(cat)
command_text=""
cwd=""
if [[ -x /usr/bin/jq ]]; then
  command_text=$(/usr/bin/jq -er 'if (.tool_input.command | type) == "string" then .tool_input.command else empty end' <<<"${input}" 2>/dev/null) ||
    deny "guard-bash could not read tool_input.command from the hook input"
  cwd=$(/usr/bin/jq -r 'if (.cwd | type) == "string" then .cwd else "" end' <<<"${input}" 2>/dev/null) || cwd=""
elif command -v python3 >/dev/null 2>&1; then
  command_text=$(python3 -I -c 'import json, sys
c = json.load(sys.stdin)["tool_input"]["command"]
assert isinstance(c, str)
sys.stdout.write(c)' <<<"${input}" 2>/dev/null) ||
    deny "guard-bash could not read tool_input.command from the hook input"
  cwd=$(python3 -I -c 'import json, sys
c = json.load(sys.stdin).get("cwd")
sys.stdout.write(c if isinstance(c, str) else "")' <<<"${input}" 2>/dev/null) || cwd=""
else
  deny "guard-bash needs jq or python3 to read the hook input"
fi
if [[ -z "${cwd}" || ! -d "${cwd}" ]]; then cwd=.; fi

current_branch() {
  (cd "${cwd}" 2>/dev/null && git branch --show-current 2>/dev/null) || true
}

# check_commit <args after commit>: denies --no-verify, its abbreviations and -n.
check_commit() {
  local w skip=0 ch rest
  for w in "$@"; do
    if [[ "${skip}" -eq 1 ]]; then
      skip=0
      continue
    fi
    case "${w}" in
      --no-v*) if [[ "--no-verify" == "${w}"* ]]; then deny "git commit --no-verify is not allowed; fix what the hook reports"; fi ;;
      --message | --file | --reuse-message | --reedit-message | --template | --author | --date | --cleanup | --fixup | --squash) skip=1 ;;
      --*) ;;
      -?*)
        rest=${w#-}
        while [[ -n "${rest}" ]]; do
          ch=${rest:0:1}
          rest=${rest:1}
          case "${ch}" in
            n) deny "git commit -n skips the hooks and is not allowed; fix what the hook reports" ;;
            m | F | C | c | t | u)
              # The option takes a value: the rest of this word, or the next word.
              if [[ -z "${rest}" ]]; then skip=1; fi
              break
              ;;
            *) ;;
          esac
        done
        ;;
      *) ;;
    esac
  done
}

# check_push <args after push>
check_push() {
  local w skip=0 force=0 remote_seen=0 refs=() r f dest cur
  for w in "$@"; do
    if [[ "${skip}" -eq 1 ]]; then
      skip=0
      continue
    fi
    case "${w}" in
      --no-v*) if [[ "--no-verify" == "${w}"* ]]; then deny "git push --no-verify is not allowed; fix what the hook reports"; fi ;;
      --all | --mirror | --branches) deny "git push ${w} would update main; push the branch by name" ;;
      --fo*) force=1 ;;
      --repo | --push-option | --receive-pack | --exec | -o) skip=1 ;;
      --*) ;;
      -?*)
        if [[ "${w}" == *f* ]]; then force=1; fi
        ;;
      *)
        if [[ "${remote_seen}" -eq 0 ]]; then remote_seen=1; else refs+=("${w}"); fi
        ;;
    esac
  done
  cur=$(current_branch)
  if [[ "${#refs[@]}" -eq 0 ]]; then
    if [[ -z "${cur}" || "${cur}" == main ]]; then
      deny "git push from main or from an unknown branch is not allowed; main changes only through a pull request"
    fi
    return 0
  fi
  for r in "${refs[@]}"; do
    f=0
    if [[ "${r}" == +* ]]; then
      f=1
      r=${r#+}
    fi
    dest=${r##*:}
    dest=${dest#refs/heads/}
    if [[ "${dest}" == HEAD ]]; then dest=${cur}; fi
    if [[ "${dest}" == main ]]; then
      deny "git push to main is not allowed; main changes only through a pull request"
    fi
    if [[ ("${force}" -eq 1 || "${f}" -eq 1) && "${dest}" != "${cur}" ]]; then
      deny "a forced push is allowed only to the current feature branch"
    fi
  done
  if [[ "${force}" -eq 1 && ( -z "${cur}" || "${cur}" == main ) ]]; then
    deny "a forced push is allowed only to the current feature branch"
  fi
}

check_git() {
  local args=("$@") j=0 sub
  while [[ "${j}" -lt "${#args[@]}" ]]; do
    case "${args[j]}" in
      -C | -c | --git-dir | --work-tree | --namespace | --exec-path | --super-prefix) j=$((j + 2)) ;;
      -*) j=$((j + 1)) ;;
      *) break ;;
    esac
  done
  if [[ "${j}" -ge "${#args[@]}" ]]; then return 0; fi
  sub=${args[j]}
  j=$((j + 1))
  case "${sub}" in
    commit) check_commit "${args[@]:j}" ;;
    push) check_push "${args[@]:j}" ;;
    *) ;;
  esac
}

# check_gh_api <args after api>
check_gh_api() {
  local w skip="" method="" fields=0 path="" write=0
  for w in "$@"; do
    case "${skip}" in
      method) method=${w} ;;
      field) fields=1 ;;
      *) ;;
    esac
    if [[ -n "${skip}" ]]; then
      skip=""
      continue
    fi
    case "${w}" in
      -X | --method) skip=method ;;
      --method=*) method=${w#--method=} ;;
      -X?*) method=${w#-X} ;;
      -f | -F | --field | --raw-field) skip=field ;;
      --field=* | --raw-field=* | -f?* | -F?* | --input=*) fields=1 ;;
      --input)
        fields=1
        skip=other
        ;;
      -H | --header | -q | --jq | -t | --template | --hostname | --cache | -p | --preview) skip=other ;;
      -*) ;;
      *) if [[ -z "${path}" ]]; then path=${w}; fi ;;
    esac
  done
  method=$(tr '[:lower:]' '[:upper:]' <<<"${method}")
  case "${method}" in
    PUT | POST | PATCH | DELETE) write=1 ;;
    "") if [[ "${fields}" -eq 1 ]]; then write=1; fi ;;
    *) ;;
  esac
  if [[ "${write}" -eq 1 ]]; then
    case "${path}" in
      *contents/* | */contents | *git/refs*) deny "gh api writes to contents/ or git/refs are not allowed; changes go through a pull request" ;;
      *) ;;
    esac
  fi
}

check_gh() {
  local args=("$@") j=0 pos=() apidx=-1 a
  while [[ "${j}" -lt "${#args[@]}" ]]; do
    a=${args[j]}
    case "${a}" in
      -R | --repo | --hostname) j=$((j + 2)) ;;
      -*) j=$((j + 1)) ;;
      *)
        pos+=("${a}")
        j=$((j + 1))
        if [[ "${#pos[@]}" -eq 1 && "${a}" == api ]]; then
          apidx=${j}
          break
        fi
        if [[ "${#pos[@]}" -ge 2 ]]; then break; fi
        ;;
    esac
  done
  if [[ "${apidx}" -ge 0 ]]; then
    check_gh_api "${args[@]:apidx}"
  elif [[ "${#pos[@]}" -ge 2 && "${pos[0]}" == pr && "${pos[1]}" == merge ]]; then
    deny "gh pr merge is not allowed; merging is the operator's decision"
  fi
}

# check_shell <args after bash|sh|zsh>: analyses the script given with -c.
check_shell() {
  local args=("$@") j=0 a
  while [[ "${j}" -lt "${#args[@]}" ]]; do
    a=${args[j]}
    case "${a}" in
      -c | -[a-zA-Z]*c)
        if [[ $((j + 1)) -lt "${#args[@]}" ]]; then analyze "${args[j + 1]}"; fi
        return 0
        ;;
      -*) ;;
      *) return 0 ;;
    esac
    j=$((j + 1))
  done
}

# check_words: the words of one simple command are in the caller's ${words}.
check_words() {
  local k=0 n=${#words[@]} w base
  for w in "${words[@]}"; do
    case "${w}" in
      *"${dollar_paren}"* | *'`'*) analyze "${w}" ;;
      *) ;;
    esac
  done
  while [[ "${k}" -lt "${n}" ]]; do
    w=${words[k]}
    base=${w##*/}
    case "${w}" in
      [A-Za-z_]*=*)
        k=$((k + 1))
        continue
        ;;
      *) ;;
    esac
    case "${base}" in
      if | then | else | elif | do | while | until | '!' | '{' | '}' | time | command | builtin | exec | nohup | nice)
        k=$((k + 1))
        continue
        ;;
      env | sudo | xargs | stdbuf)
        k=$((k + 1))
        while [[ "${k}" -lt "${n}" ]]; do
          case "${words[k]}" in
            -* | *=*) k=$((k + 1)) ;;
            *) break ;;
          esac
        done
        continue
        ;;
      git) check_git "${words[@]:k+1}" ;;
      gh) check_gh "${words[@]:k+1}" ;;
      bash | sh | zsh | dash | ksh) check_shell "${words[@]:k+1}" ;;
      eval) analyze "${words[*]:k+1}" ;;
      *) ;;
    esac
    return 0
  done
}

# analyze <command text>: splits into words and simple commands, checking each.
analyze() {
  local cmd=${1} i=0 n c nx q="" word="" have=0
  local words=()
  n=${#cmd}
  while [[ "${i}" -lt "${n}" ]]; do
    c=${cmd:i:1}
    if [[ "${q}" == "'" ]]; then
      if [[ "${c}" == "'" ]]; then q=""; else word+=${c}; fi
    elif [[ "${q}" == '"' ]]; then
      if [[ "${c}" == '"' ]]; then
        q=""
      elif [[ "${c}" == "${backslash}" ]]; then
        nx=${cmd:i+1:1}
        case "${nx}" in
          '"' | "${backslash}" | '$' | '`')
            word+=${nx}
            i=$((i + 1))
            ;;
          *) word+=${c} ;;
        esac
      else
        word+=${c}
      fi
    else
      case "${c}" in
        "'")
          q="'"
          have=1
          ;;
        '"')
          q='"'
          have=1
          ;;
        "${backslash}")
          i=$((i + 1))
          word+=${cmd:i:1}
          have=1
          ;;
        ' ' | $'\t' | $'\r')
          if [[ "${have}" -eq 1 ]]; then words+=("${word}"); fi
          word=""
          have=0
          ;;
        ';' | '&' | '|' | $'\n' | '(' | ')' | '`')
          if [[ "${have}" -eq 1 ]]; then words+=("${word}"); fi
          word=""
          have=0
          if [[ "${#words[@]}" -gt 0 ]]; then check_words; fi
          words=()
          ;;
        *)
          word+=${c}
          have=1
          ;;
      esac
    fi
    i=$((i + 1))
  done
  if [[ -n "${q}" ]]; then deny "guard-bash could not parse the command: unterminated quote"; fi
  if [[ "${have}" -eq 1 ]]; then words+=("${word}"); fi
  if [[ "${#words[@]}" -gt 0 ]]; then check_words; fi
}

analyze "${command_text}"
exit 0
