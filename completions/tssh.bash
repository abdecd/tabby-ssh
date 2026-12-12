# Bash completion for tssh. Source this file to enable it.
_tssh_completion() {
    local cur=${COMP_WORDS[COMP_CWORD]} word profile escaped quote= lead=
    local command_name=${COMP_WORDS[0]}
    local -a matches=()
    local -a config=()
    local i j literal=0 wants_profile=0 has_profile=0
    COMPREPLY=()

    for ((i = 1; i < COMP_CWORD; i++)); do
        word=${COMP_WORDS[i]}
        case $word in
            --config|-config)
                if ((i + 1 == COMP_CWORD)); then
                    _tssh_config_completion "$cur"
                    return 0
                fi
                if [[ ${COMP_WORDS[i + 1]} == '=' ]]; then
                    ((i++))
                    if ((i + 1 >= COMP_CWORD)); then
                        _tssh_config_completion "$cur"
                        return 0
                    fi
                fi
                ((i++))
                config=(--config "$(_tssh_unquote_path "${COMP_WORDS[i]}")")
                ;;
            --config=*|-config=*) config=(--config "$(_tssh_unquote_path "${word#*=}")") ;;
            --pw|-pw|--show-password|-show-password|--skip-saved-password|-skip-saved-password|\
            --pw=*|-pw=*|--show-password=*|-show-password=*|--skip-saved-password=*|-skip-saved-password=*)
                wants_profile=1
                # With the default COMP_WORDBREAKS, a Go bool assignment can
                # arrive in three pieces: flag, '=', and value.
                if [[ ${COMP_WORDS[i + 1]} == '=' ]]; then
                    ((i + 2 < COMP_CWORD)) || return 0
                    ((i += 2))
                fi
                ;;
            --list|-list|-v|--v|-k|--k|--help|-help|-h) return 0 ;;
            --) literal=1; ((i++)); break ;;
            -?*) return 0 ;;
            *)
                ((has_profile == 0)) || return 0
                # Walk a complete profile, including Readline's : or = splits,
                # so options and --config values can be completed after it.
                j=$i
                while [[ ${COMP_WORDS[j + 1]} == : || ${COMP_WORDS[j + 1]} == = ]]; do
                    ((j + 2 < COMP_CWORD)) || break 2
                    ((j += 2))
                done
                i=$j
                has_profile=1
                ;;
        esac
    done

    # Readline splits an unquoted name at : and =. Reassemble its prefix
    # for matching, but replace only the part after the last word break.
    if ((has_profile && literal)); then
        return 0
    fi
    if ((i < COMP_CWORD)) || [[ $cur == : || $cur == = ]]; then
        if [[ $cur == : || $cur == = ]]; then
            cur=
        fi
        for ((j = i; j <= COMP_CWORD; j++)); do
            word=${COMP_WORDS[j]}
            if [[ $word == : || $word == = ]]; then
                lead+=${COMP_WORDS[j-1]}$word
                if ((j == COMP_CWORD - 1 || j == COMP_CWORD)); then
                    break
                fi
                ((j++))
            elif ((j + 1 > COMP_CWORD)) || [[ ${COMP_WORDS[j+1]} != : && ${COMP_WORDS[j+1]} != = ]]; then
                return 0
            fi
        done
    fi
    if ((!literal)) && [[ $cur == --config=* || $cur == -config=* ]]; then
        _tssh_config_completion "${cur#*=}"
        return 0
    fi
    if ((!literal)) && { [[ $cur == -* ]] || ((has_profile)); }; then
        local -a flags=(--config --help)
        if ((!wants_profile)); then
            flags+=(--pw --show-password --skip-saved-password)
            if ((!has_profile)); then
                flags+=(--list -v -k)
            fi
        fi
        for word in "${flags[@]}"; do
            if [[ $word == "$cur"* ]]; then
                COMPREPLY+=("$word")
            fi
        done
        return 0
    fi

    if [[ $cur == \"* || $cur == \'* ]]; then
        quote=${cur:0:1}
        cur=${cur:1}
    fi
    if [[ $quote != "'" ]]; then
        cur=${cur//\\ / }
    fi

    # No tty on stdin: an encrypted config without a cached unlock cannot
    # prompt, and diagnostics must not be printed into the edit buffer.
    while IFS= read -r profile; do
        if [[ -n $profile && $profile == "$lead$cur"* && ( $literal == 1 || $profile != -* ) ]]; then
            matches+=("$profile")
        fi
    done < <(command "$command_name" "${config[@]}" --list </dev/null 2>/dev/null)
    for profile in "${matches[@]}"; do
        profile=${profile#"$lead"}
        case $quote in
            "'") escaped=${profile//\'/\'\\\'\'} ;;
            '"')
                # History expansion can rewrite ! inside double quotes.
                [[ $profile != *'!'* ]] || continue
                escaped=${profile//\\/\\\\}
                escaped=${escaped//\"/\\\"}
                escaped=${escaped//\$/\\\$}
                escaped=${escaped//\`/\\\`}
                ;;
            *) printf -v escaped '%q' "$profile" ;;
        esac
        if ((${#matches[@]} == 1)); then
            escaped+=$quote
        fi
        COMPREPLY+=("$escaped")
    done
}

_tssh_unquote_path() {
    local path=$1
    case $path in
        \"*\"|\'*\') path=${path:1:${#path}-2} ;;
        *) path=${path//\\ / } ;;
    esac
    if [[ $path == '~/'* ]]; then
        path=$HOME/${path:2}
    fi
    printf '%s' "$path"
}

_tssh_config_completion() {
    local prefix file
    prefix=$(_tssh_unquote_path "$1")
    while IFS= read -r file; do
        COMPREPLY+=("$file")
    done < <(compgen -f -- "$prefix")
    compopt +o noquote -o filenames 2>/dev/null || :
}

complete -o noquote -F _tssh_completion tssh ./tssh
