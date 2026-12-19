package rd

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeSource struct {
	frames [][]byte
	err    error
	block  bool
}

func (f *fakeSource) Start(ctx context.Context, emit func(au []byte)) error {
	for _, au := range f.frames {
		emit(au)
	}
	if f.block {
		<-ctx.Done()
		return nil
	}
	return f.err
}

type fakeInjector struct {
	mu     sync.Mutex
	events []InputEvent
}

func (f *fakeInjector) Apply(ev InputEvent) {
	f.mu.Lock()
	f.events = append(f.events, ev)
	f.mu.Unlock()
}

func runTestAgent(t *testing.T, src VideoSource, inj Injector) string {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		_ = RunAgent(ctx, AgentOptions{
			Dir:         dir,
			NewSource:   func() VideoSource { return src },
			NewInjector: func() Injector { return inj },
		})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !AgentReachable(dir) {
		if time.Now().After(deadline) {
			t.Fatal("agent never became reachable")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return dir
}

func TestAgentHostStreamsFramesAndInput(t *testing.T) {
	inj := &fakeInjector{}
	dir := runTestAgent(t, &fakeSource{frames: [][]byte{{1, 2, 3}, {4, 5}}, block: true}, inj)
	src, injector := NewAgentHost(dir, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got [][]byte
	done := make(chan error, 1)
	go func() {
		done <- src.Start(ctx, func(au []byte) { got = append(got, append([]byte(nil), au...)) })
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(got) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("got %d frames, want 2", len(got))
		}
		time.Sleep(10 * time.Millisecond)
	}
	injector.Apply(InputEvent{Type: "mouse", X: 7, Y: 9})
	for {
		inj.mu.Lock()
		n := len(inj.events)
		inj.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("input event never reached the agent injector")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Start after cancel: %v", err)
	}
}

func TestAgentHostSurfacesCaptureError(t *testing.T) {
	dir := runTestAgent(t, &fakeSource{err: errors.New("ffmpeg 未产生任何画面帧（缺屏幕录制权限）")}, &fakeInjector{})
	src, _ := NewAgentHost(dir, nil)
	err := src.Start(context.Background(), func([]byte) {})
	if err == nil || err.Error() != "ffmpeg 未产生任何画面帧（缺屏幕录制权限）" {
		t.Fatalf("capture error not surfaced verbatim: %v", err)
	}
}

func TestAgentHostMissingAgentExplains(t *testing.T) {
	src, _ := NewAgentHost(t.TempDir(), nil)
	err := src.Start(context.Background(), func([]byte) {})
	if err == nil {
		t.Fatal("missing agent must error, not black-screen")
	}
	t.Logf("missing-agent error: %v", err)
}

func TestTailLines(t *testing.T) {
	if got := tailLines("a\n\nb\nc\n", 2); got != "b | c" {
		t.Fatalf("tailLines = %q", got)
	}
	if got := tailLines("", 3); got != "(empty)" {
		t.Fatalf("tailLines empty = %q", got)
	}
}
