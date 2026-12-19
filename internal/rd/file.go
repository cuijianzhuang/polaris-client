package rd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

// File transfer over a dedicated "file" data channel (ordered,
// reliable). Control messages are JSON text; chunks are binary.
// One transfer at a time per session; the receiver acks every
// MiB and the sender keeps at most 4 MiB unacked in flight, so a
// slow disk or relay path cannot balloon memory. Bytes travel
// only over the mesh tunnel, never through the panel.
type fileControl struct {
	Type     string `json:"type"` // offer|accept|reject|ack|done|error
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Received int64  `json:"received,omitempty"`
	Error    string `json:"error,omitempty"`
}

const (
	fileChunk   = 64 << 10
	fileWindow  = 4 << 20
	fileAckStep = 1 << 20
)

type fileSendState struct {
	mu      sync.Mutex
	id      string
	acked   int64
	accept  chan error
	done    chan error
	ackCh   chan struct{}
	started bool
}

// SendFile streams path to the host. progress (optional) is
// called with bytes handed to the channel. Blocks until the
// host confirms the complete file or ctx ends.
func (s *Session) SendFile(ctx context.Context, path string, progress func(sent, total int64)) error {
	if s.FileDC == nil {
		return fmt.Errorf("文件通道未建立（对方客户端版本过旧？）")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("不支持发送文件夹")
	}
	s.fileMu.Lock()
	if s.fileSend != nil && s.fileSend.started {
		s.fileMu.Unlock()
		return fmt.Errorf("已有文件正在发送")
	}
	st := &fileSendState{
		id:     fmt.Sprintf("%d", time.Now().UnixNano()),
		accept: make(chan error, 1),
		done:   make(chan error, 1),
		ackCh:  make(chan struct{}, 1),
	}
	s.fileSend = st
	s.fileMu.Unlock()
	defer func() {
		s.fileMu.Lock()
		s.fileSend = nil
		s.fileMu.Unlock()
	}()

	offer, _ := json.Marshal(fileControl{
		Type: "offer", ID: st.id, Name: filepath.Base(path), Size: info.Size(),
	})
	if err := s.FileDC.SendText(string(offer)); err != nil {
		return err
	}
	select {
	case err := <-st.accept:
		if err != nil {
			return err
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(30 * time.Second):
		return fmt.Errorf("对方未响应文件发送请求")
	}
	st.mu.Lock()
	st.started = true
	st.mu.Unlock()

	buf := make([]byte, fileChunk)
	var sent int64
	for {
		// Flow control: wait for acks when the window is full.
		for {
			st.mu.Lock()
			unacked := sent - st.acked
			st.mu.Unlock()
			if unacked < fileWindow {
				break
			}
			select {
			case <-st.ackCh:
			case err := <-st.done:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			if err := s.FileDC.Send(buf[:n]); err != nil {
				return err
			}
			sent += int64(n)
			if progress != nil {
				progress(sent, info.Size())
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	select {
	case err := <-st.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(60 * time.Second):
		return fmt.Errorf("等待对方确认接收超时")
	}
}

// wireFileSender handles host replies on the controller side.
func (s *Session) wireFileSender() {
	s.FileDC.OnMessage(func(msg webrtc.DataChannelMessage) {
		if !msg.IsString {
			return
		}
		var c fileControl
		if json.Unmarshal(msg.Data, &c) != nil {
			return
		}
		s.fileMu.Lock()
		st := s.fileSend
		s.fileMu.Unlock()
		if st == nil || c.ID != st.id {
			return
		}
		switch c.Type {
		case "accept":
			select {
			case st.accept <- nil:
			default:
			}
		case "reject", "error":
			err := fmt.Errorf("%s", c.Error)
			select {
			case st.accept <- err:
			default:
			}
			select {
			case st.done <- err:
			default:
			}
		case "ack":
			st.mu.Lock()
			st.acked = c.Received
			st.mu.Unlock()
			select {
			case st.ackCh <- struct{}{}:
			default:
			}
		case "done":
			select {
			case st.done <- nil:
			default:
			}
		}
	})
}

type fileRecvState struct {
	id       string
	name     string
	size     int64
	received int64
	acked    int64
	f        *os.File
	path     string
}

// wireFileReceiver is the host side: offers land in dir (the
// state dir's downloads/ — writable by daemon and agent alike,
// readable by the app), names sanitized and deduplicated.
func (h *HostServer) wireFileReceiver(dc *webrtc.DataChannel) {
	var mu sync.Mutex
	var cur *fileRecvState
	send := func(c fileControl) {
		raw, _ := json.Marshal(c)
		_ = dc.SendText(string(raw))
	}
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		mu.Lock()
		defer mu.Unlock()
		if msg.IsString {
			var c fileControl
			if json.Unmarshal(msg.Data, &c) != nil || c.Type != "offer" {
				return
			}
			if h.Permissions != nil {
				if _, _, fileOK := h.Permissions(); !fileOK {
					h.logf("rd: rejected file %q (host permission off)", c.Name)
					send(fileControl{Type: "reject", ID: c.ID, Error: "对方已禁用文件传输"})
					return
				}
			}
			if cur != nil {
				send(fileControl{Type: "reject", ID: c.ID, Error: "对方正在接收另一个文件"})
				return
			}
			name := sanitizeFileName(c.Name)
			if name == "" || c.Size < 0 {
				send(fileControl{Type: "reject", ID: c.ID, Error: "文件名无效"})
				return
			}
			dir := h.FileDir
			if dir == "" {
				send(fileControl{Type: "reject", ID: c.ID, Error: "对方未配置接收目录"})
				return
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				send(fileControl{Type: "reject", ID: c.ID, Error: err.Error()})
				return
			}
			path := dedupePath(filepath.Join(dir, name))
			f, err := os.Create(path)
			if err != nil {
				send(fileControl{Type: "reject", ID: c.ID, Error: err.Error()})
				return
			}
			cur = &fileRecvState{id: c.ID, name: name, size: c.Size, f: f, path: path}
			h.logf("rd: receiving file %s (%d bytes) -> %s", name, c.Size, path)
			send(fileControl{Type: "accept", ID: c.ID})
			if c.Size == 0 {
				finishRecv(h, &cur, send)
			}
			return
		}
		if cur == nil {
			return
		}
		n, err := cur.f.Write(msg.Data)
		cur.received += int64(n)
		if err != nil {
			cur.f.Close()
			_ = os.Remove(cur.path)
			send(fileControl{Type: "error", ID: cur.id, Error: err.Error()})
			cur = nil
			return
		}
		if cur.received-cur.acked >= fileAckStep {
			cur.acked = cur.received
			send(fileControl{Type: "ack", ID: cur.id, Received: cur.received})
		}
		if cur.received >= cur.size {
			finishRecv(h, &cur, send)
		}
	})
}

func finishRecv(h *HostServer, cur **fileRecvState, send func(fileControl)) {
	st := *cur
	*cur = nil
	_ = st.f.Close()
	h.logf("rd: received file %s (%d bytes)", st.path, st.received)
	send(fileControl{Type: "done", ID: st.id, Received: st.received})
	if h.OnFileReceived != nil {
		h.OnFileReceived(st.path, st.received)
	}
}

func sanitizeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimSpace(name)
	if name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return ""
	}
	return name
}

func dedupePath(path string) string {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
}
