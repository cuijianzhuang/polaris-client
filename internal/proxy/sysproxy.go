package proxy

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

func isWindows() bool { return runtime.GOOS == "windows" }

// SysProxyCommands returns the command list that enables or disables
// the OS system proxy for 127.0.0.1:LocalPort. It is a pure function
// so the shapes are unit-testable; ApplySysProxy executes them.
// Linux outside GNOME has no universal system proxy — the plan then
// contains no commands and the caller tells the user to set their
// environment manually.
func SysProxyCommands(goos string, enable bool) [][]string {
	switch goos {
	case "windows":
		if enable {
			return [][]string{
				{"reg", "add", `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "1", "/f"},
				{"reg", "add", `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`, "/v", "ProxyServer", "/t", "REG_SZ", "/d", fmt.Sprintf("127.0.0.1:%d", LocalPort), "/f"},
				{"reg", "add", `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`, "/v", "ProxyOverride", "/t", "REG_SZ", "/d", "<local>", "/f"},
			}
		}
		return [][]string{
			{"reg", "add", `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "0", "/f"},
		}
	case "darwin":
		// The common case is Wi-Fi; other services are left alone in PX0.
		if enable {
			return [][]string{
				{"networksetup", "-setwebproxy", "Wi-Fi", "127.0.0.1", fmt.Sprint(LocalPort)},
				{"networksetup", "-setsecurewebproxy", "Wi-Fi", "127.0.0.1", fmt.Sprint(LocalPort)},
				{"networksetup", "-setwebproxystate", "Wi-Fi", "on"},
				{"networksetup", "-setsecurewebproxystate", "Wi-Fi", "on"},
			}
		}
		return [][]string{
			{"networksetup", "-setwebproxystate", "Wi-Fi", "off"},
			{"networksetup", "-setsecurewebproxystate", "Wi-Fi", "off"},
		}
	case "linux":
		if enable {
			return [][]string{
				{"gsettings", "set", "org.gnome.system.proxy", "mode", "manual"},
				{"gsettings", "set", "org.gnome.system.proxy.http", "host", "127.0.0.1"},
				{"gsettings", "set", "org.gnome.system.proxy.http", "port", fmt.Sprint(LocalPort)},
				{"gsettings", "set", "org.gnome.system.proxy.https", "host", "127.0.0.1"},
				{"gsettings", "set", "org.gnome.system.proxy.https", "port", fmt.Sprint(LocalPort)},
			}
		}
		return [][]string{
			{"gsettings", "set", "org.gnome.system.proxy", "mode", "none"},
		}
	}
	return nil
}

// ApplySysProxy executes the plan for the current OS.
func ApplySysProxy(enable bool) error {
	cmds := SysProxyCommands(runtime.GOOS, enable)
	if len(cmds) == 0 {
		return fmt.Errorf("no system-proxy automation on %s; set your proxy to 127.0.0.1:%d manually", runtime.GOOS, LocalPort)
	}
	for _, c := range cmds {
		out, err := exec.Command(c[0], c[1:]...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %v: %s", strings.Join(c, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}
