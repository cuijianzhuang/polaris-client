package store

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Command channel: the app asks the daemon to apply a state
// change over the same unix socket that serves status, instead
// of only dropping a file the daemon polls. The daemon applies
// the change (writing the same state files, so CLI and
// fallbacks stay consistent) and wakes the affected loop
// immediately. Auth is a per-boot random token in cmd-token:
// on unix the daemon chowns it to the state-dir owner with
// 0600, so the trust boundary matches the state files
// themselves (whoever can write them could already command
// the daemon by file). Windows relies on the ProgramData ACL,
// the same boundary as today's files.

type Command struct {
	Method string          `json:"method"`
	Token  string          `json:"token"`
	Params json.RawMessage `json:"params,omitempty"`
}

type CommandReply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func CommandTokenPath(dir string) string { return filepath.Join(dir, "cmd-token") }

func ReadCommandToken(dir string) string {
	raw, err := os.ReadFile(CommandTokenPath(dir))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// SendCommand delivers one command to the daemon; ok=false
// means no daemon answered (caller falls back to file writes).
func SendCommand(dir, method string, params any) (reply CommandReply, ok bool) {
	token := ReadCommandToken(dir)
	if token == "" {
		return reply, false
	}
	var rawParams json.RawMessage
	if params != nil {
		rawParams, _ = json.Marshal(params)
	}
	conn, err := net.DialTimeout("unix", DaemonSocketPath(dir), 250*time.Millisecond)
	if err != nil {
		return reply, false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	raw, _ := json.Marshal(Command{Method: method, Token: token, Params: rawParams})
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return reply, false
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return reply, false
	}
	if json.Unmarshal(line, &reply) != nil {
		return reply, false
	}
	return reply, true
}
