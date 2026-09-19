package main

import (
	"fmt"
	"strings"
)

func validCompletionShell(shell string) bool {
	return shell == "bash" || shell == "zsh" || shell == "fish"
}

func renderCompletions(shell string) (string, error) {
	switch shell {
	case "bash":
		return bashCompletion, nil
	case "zsh":
		return zshCompletion, nil
	case "fish":
		var script strings.Builder
		script.WriteString("# workspace-launcher completions\n")
		for _, name := range []string{"workspace-launcher", "wl", "workspace-launcher-cd"} {
			fmt.Fprintf(&script, "complete -c %s -f\n", name)
			fmt.Fprintf(&script, "complete -c %s -n 'not contains -- (commandline -opc)[-1] --query --recency --fzf-style --jobs --completion --pin --unpin; and not string match -qr -- \"^--(query|recency|fzf-style|jobs|completion)=\" (commandline -ct)' -a '(__fish_complete_directories)'\n", name)
			for _, option := range []string{"bash", "zsh", "fish", "bindings", "language", "no-language", "git", "no-git", "dirty", "no-dirty", "clear-history", "help", "version"} {
				fmt.Fprintf(&script, "complete -c %s -l %s\n", name, option)
			}
			fmt.Fprintf(&script, "complete -c %s -s h -l help -d 'Show help'\ncomplete -c %s -s v -l version -d 'Show version'\n", name, name)
			for _, spec := range []struct{ option, values string }{
				{"recency", "mtime git opened"}, {"fzf-style", "full minimal plain"}, {"completion", "bash zsh fish"},
				{"query", ""}, {"jobs", ""}, {"pin", "(__fish_complete_directories)"}, {"unpin", "(__fish_complete_directories)"},
			} {
				fmt.Fprintf(&script, "complete -c %s -l %s -x -a '%s'\n", name, spec.option, spec.values)
			}
		}
		return script.String(), nil
	default:
		return "", fmt.Errorf("invalid completion shell: %s", shell)
	}
}

const bashCompletion = `# workspace-launcher completions
_workspace_launcher_complete() {
    local cur prev opt value prefix='' word i positional=0
    COMPREPLY=()
    cur=${COMP_WORDS[COMP_CWORD]}
    prev=${COMP_WORDS[COMP_CWORD-1]}
    for ((i=1; i<COMP_CWORD; i++)); do
        case ${COMP_WORDS[i]} in
            --) positional=1; break ;;
            --query|--recency|--fzf-style|--jobs|--completion|--pin|--unpin) ((i++)) ;;
        esac
    done
    if (( ! positional )); then
        opt=$prev
        value=$cur
        if [[ $cur == --*=* ]]; then
            opt=${cur%%=*}; value=${cur#*=}; prefix=$opt=
        elif [[ $cur == = ]]; then
            value=''
        elif [[ $prev == = && $COMP_CWORD -ge 2 ]]; then
            opt=${COMP_WORDS[COMP_CWORD-2]}
        fi
        case $opt in
            --recency) word='mtime git opened' ;;
            --fzf-style) word='full minimal plain' ;;
            --completion) word='bash zsh fish' ;;
            --query|--jobs) return 0 ;;
            --pin|--unpin)
                while IFS= read -r word; do COMPREPLY+=("$prefix$word"); done < <(compgen -d -- "$value")
                compopt -o filenames 2>/dev/null || :
                return 0 ;;
            *) word='' ;;
        esac
        if [[ -n $word ]]; then
            while IFS= read -r word; do COMPREPLY+=("$prefix$word"); done < <(compgen -W "$word" -- "$value")
            return 0
        fi
        if [[ $cur == -* ]]; then
            COMPREPLY=( $(compgen -W '--bash --zsh --fish --bindings --query --recency --fzf-style --jobs --completion --pin --unpin --clear-history --language --no-language --git --no-git --dirty --no-dirty --help --version -h -v' -- "$cur") )
            return 0
        fi
    fi
    while IFS= read -r word; do COMPREPLY+=("$word"); done < <(compgen -d -- "$cur")
    compopt -o filenames 2>/dev/null || :
}
complete -F _workspace_launcher_complete workspace-launcher wl workspace-launcher-cd
`

const zshCompletion = `#compdef workspace-launcher wl workspace-launcher-cd
_workspace_launcher() {
    _arguments -s \
        '--bash[Print bash integration]' \
        '--zsh[Print zsh integration]' \
        '--fish[Print fish integration]' \
        '--bindings[Include Ctrl-G bindings]' \
        '--query=[Initial query]:query:' \
        '--recency=[Sort mode]:mode:(mtime git opened)' \
        '--fzf-style=[Picker style]:style:(full minimal plain)' \
        '--jobs=[Parallel jobs]:positive integer:' \
        '--completion=[Print completion script]:shell:(bash zsh fish)' \
        '--pin[Pin workspace]:directory:_files -/' \
        '--unpin[Unpin workspace]:directory:_files -/' \
        '--clear-history[Clear visits, keeping pins]' \
        '--language[Show language]' '--no-language[Hide language]' \
        '--git[Show git metadata]' '--no-git[Hide git metadata]' \
        '--dirty[Check dirty status]' '--no-dirty[Disable dirty checks]' \
        '(-h --help)'{-h,--help}'[Show help]' \
        '(-v --version)'{-v,--version}'[Show version]' \
        '*:root directory:_files -/'
}
compdef _workspace_launcher workspace-launcher wl workspace-launcher-cd
`
