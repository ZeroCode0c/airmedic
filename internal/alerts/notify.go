package alerts

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"time"
)

const notifyTitle = "airmedic"

// winToast reads the text from $env:AIRMEDIC_NOTIFY: arguments after -Command
// are parsed as PowerShell code, so the message must never be one.
const winToast = `$m=$env:AIRMEDIC_NOTIFY;[Windows.UI.Notifications.ToastNotificationManager,Windows.UI.Notifications,ContentType=WindowsRuntime]>$null;` +
	`$x=[Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent(1);` +
	`$x.GetElementsByTagName('text')[0].AppendChild($x.CreateTextNode($m))>$null;` +
	`[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('airmedic').Show([Windows.UI.Notifications.ToastNotification]::new($x))`

// NotifyCommand is the program, argv and extra environment that show msg as a
// desktop notification on this OS. No shell is involved: msg is one argv item
// (osascript reads it through `on run argv`) or an environment variable.
func NotifyCommand(msg string) (name string, args []string, env []string) {
	return notifyCommandFor(runtime.GOOS, msg)
}

func notifyCommandFor(goos, msg string) (string, []string, []string) {
	switch goos {
	case "darwin":
		return "osascript", []string{
			"-e", "on run argv", "-e", "display notification (item 1 of argv) with title (item 2 of argv)", "-e", "end run",
			msg, notifyTitle,
		}, nil
	case "windows":
		return "powershell", []string{"-NoProfile", "-NonInteractive", "-Command", winToast}, []string{"AIRMEDIC_NOTIFY=" + msg}
	default:
		return "notify-send", []string{notifyTitle, msg}, nil
	}
}

func runNotify(name string, args, env []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	_ = cmd.Run() // best effort
}
