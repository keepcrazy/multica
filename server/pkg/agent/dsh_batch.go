package agent

import "strings"

// windowsBatchCommandLine builds the command passed to cmd.exe for a batch
// launcher whose arguments must survive re-tokenisation by %*.
func windowsBatchCommandLine(comspec, path string, args []string) string {
	quote := func(value string) string {
		// Windows filenames cannot contain a double quote.
		// shortcut: cmd.exe expands %VAR% inside quotes; upgrade if daemon
		// scratch paths become user-controlled and may contain paired percents.
		return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
	}
	var b strings.Builder
	b.WriteString(quote(comspec))
	b.WriteString(` /d /s /c "`)
	b.WriteString(quote(path))
	for _, arg := range args {
		b.WriteByte(' ')
		b.WriteString(quote(arg))
	}
	b.WriteByte('"')
	return b.String()
}
