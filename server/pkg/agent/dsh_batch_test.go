package agent

import "testing"

func TestWindowsBatchCommandLineQuotesSpacedArguments(t *testing.T) {
	comspec := `C:\Windows\System32\cmd.exe`
	launcher := `C:\Users\Jane Doe\AppData\Local\Programs\DeepSeek Harness\resources\runtime\cli\bin\dsh.cmd`
	patch := `C:\Users\Jane Doe\AppData\Local\Temp\Multica DSH Space Test\dsh-native-storage.yml`
	got := windowsBatchCommandLine(comspec, launcher, []string{"--patch", patch, "--profile", "acp"})
	want := `"C:\Windows\System32\cmd.exe" /d /s /c ""C:\Users\Jane Doe\AppData\Local\Programs\DeepSeek Harness\resources\runtime\cli\bin\dsh.cmd" "--patch" "C:\Users\Jane Doe\AppData\Local\Temp\Multica DSH Space Test\dsh-native-storage.yml" "--profile" "acp""`
	if got != want {
		t.Fatalf("command line = %q, want %q", got, want)
	}
}
