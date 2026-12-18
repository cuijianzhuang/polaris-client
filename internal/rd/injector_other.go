//go:build !windows && !darwin

package rd

func osInjector(logf func(format string, args ...any)) Injector {
	return LogInjector{Logf: logf}
}
