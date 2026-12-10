package notify

import (
	"strings"

	"github.com/YoanWai/agent-manager/internal/pwsh"
)

// powershellFallback is where Windows keeps PowerShell when WSL interop
// has not put it on PATH.
const powershellFallback = "/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"

// toastAppID is PowerShell's own application id, the one Windows already
// trusts to show toasts, so no Start Menu registration is needed.
const toastAppID = `{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`

// toastScript reads the banner text from the environment, so the content
// never touches PowerShell quoting, and escapes it on the way into XML.
const toastScript = `
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$title = [System.Security.SecurityElement]::Escape($env:AM_TOAST_TITLE)
$subtitle = [System.Security.SecurityElement]::Escape($env:AM_TOAST_SUBTITLE)
$body = [System.Security.SecurityElement]::Escape($env:AM_TOAST_BODY)
$sound = [System.Security.SecurityElement]::Escape($env:AM_TOAST_SOUND)
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml("<toast><visual><binding template='ToastGeneric'><text>$title</text><text>$subtitle</text><text>$body</text></binding></visual><audio src='$sound'/></toast>")
$toast = New-Object Windows.UI.Notifications.ToastNotification $xml
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:AM_TOAST_APPID).Show($toast)
`

// toastEnvNames are the variables the toast script reads. WSL interop hands
// a variable to a Windows process only when WSLENV names it.
var toastEnvNames = []string{"AM_TOAST_TITLE", "AM_TOAST_SUBTITLE", "AM_TOAST_BODY", "AM_TOAST_SOUND", "AM_TOAST_APPID"}

// withWSLENV appends each of names that the colon-separated list does not
// already carry, so the user's own entries and their /p /u /l flags stay.
func withWSLENV(existing string, names []string) string {
	have := map[string]bool{}
	for _, entry := range strings.Split(existing, ":") {
		name, _, _ := strings.Cut(entry, "/")
		have[name] = true
	}
	out := existing
	for _, name := range names {
		if have[name] {
			continue
		}
		if out != "" && !strings.HasSuffix(out, ":") {
			out += ":"
		}
		out += name
	}
	return out
}

func windowsToast(subtitle, body, sound string) error {
	shell, err := lookPath("powershell.exe")
	if err != nil {
		shell = powershellFallback
	}
	return runEnv(map[string]string{
		"AM_TOAST_TITLE":    "agent-manager",
		"AM_TOAST_SUBTITLE": subtitle,
		"AM_TOAST_BODY":     body,
		"AM_TOAST_SOUND":    sound,
		"AM_TOAST_APPID":    toastAppID,
		"WSLENV":            withWSLENV(getenv("WSLENV"), toastEnvNames),
	}, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", pwsh.EncodedCommand(toastScript))
}
