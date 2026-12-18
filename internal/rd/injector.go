package rd

// NewInjector returns the OS input injector for this platform:
// real SendInput on Windows, the logging stub elsewhere (the
// design's v1 host platform is Windows; other hosts still log
// what they would have done).
func NewInjector(logf func(format string, args ...any)) Injector {
	return osInjector(logf)
}
