package main

import (
	"os/exec"
	"strings"
)

func fileListCommand(configured string, lookPath func(string) (string, error)) string {
	if strings.TrimSpace(configured) != "" {
		return configured
	}
	if _, err := lookPath("loc"); err == nil {
		return "loc"
	}
	if _, err := lookPath("eza"); err == nil {
		return "eza --long --group-directories-first --color=always"
	}
	return "ls"
}

// fzf owns the reload process, so leaving the menu cancels a slow listing.
func buildFileListingScript(cfg config, state pickerState) string {
	command := fileListCommand(cfg.fileListCommand, exec.LookPath)
	return "#!/bin/sh\n" +
		"target=$(cat " + shellSingleQuote(pickerActionPath(state, "action-target")) + ")\n" +
		"{\n" +
		"  cd -- \"$target\" && sh -c " + shellSingleQuote(command) + "\n" +
		"  status=$?\n" +
		"  if [ \"$status\" -ne 0 ]; then printf '\\n[File listing failed: exit %s]\\n' \"$status\"; fi\n" +
		"} 2>&1 | awk '{ printf \"file:%d\\t\\t\\t\\t%s\\n\", NR, $0 } END { if (NR == 0) print \"file:empty\\t\\t\\t\\t[No output]\" }'\n"
}
