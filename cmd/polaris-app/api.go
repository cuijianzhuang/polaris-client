package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/cuijianzhuang/polaris-client/internal/appui"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/proxy"
	"github.com/cuijianzhuang/polaris-client/internal/rd"
)

// apiServer wraps the embedded-asset handler with a tiny JSON
// API at /api/call: {method, args} -> {result} | {error}. Using
// our own endpoint instead of generated bindings keeps the
// frontend free of build tooling and insulates it from Wails
// alpha API churn.
type apiServer struct {
	svc     *appui.Service
	next    http.Handler
	openURL func(string)
	// pickFile opens the native file dialog (set by main once
	// the wails app exists); "" means the user cancelled.
	pickFile func() (string, error)
}

type callRequest struct {
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args"`
}

func (s *apiServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Viewer page + bridge on the shell's own origin: a loopback
	// http iframe is blocked in WKWebView and never loads.
	if strings.HasPrefix(r.URL.Path, "/rd-viewer/") || r.URL.Path == "/rd-viewer" {
		s.svc.ViewerHandler().ServeHTTP(w, r)
		return
	}
	if r.URL.Path != "/api/call" {
		s.next.ServeHTTP(w, r)
		return
	}
	var req callRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeResult(w, nil, err)
		return
	}
	res, err := s.dispatch(req.Method, req.Args)
	writeResult(w, res, err)
}

func writeResult(w http.ResponseWriter, res any, err error) {
	w.Header().Set("Content-Type", "application/json")
	out := map[string]any{}
	if err != nil {
		out["error"] = err.Error()
	} else {
		out["result"] = res
	}
	_ = json.NewEncoder(w).Encode(out)
}

func arg[T any](args []json.RawMessage, i int) (T, error) {
	var v T
	if i >= len(args) {
		return v, nil
	}
	err := json.Unmarshal(args[i], &v)
	return v, err
}

func (s *apiServer) dispatch(method string, args []json.RawMessage) (any, error) {
	svc := s.svc
	switch method {
	case "Snapshot":
		return svc.Snapshot(), nil
	case "Version":
		return svc.Version, nil
	case "DataDir":
		return svc.Dir, nil
	case "SetSuspended":
		v, err := arg[bool](args, 0)
		svc.SetSuspended(v)
		return nil, err
	case "SetProxyMode":
		v, err := arg[string](args, 0)
		if err == nil {
			err = svc.SetProxyMode(v)
		}
		return nil, err
	case "MeshNodes":
		return svc.MeshNodes(), nil
	case "SelectOVPNNode":
		id, _ := arg[string](args, 0)
		return nil, svc.SelectOVPNNode(id)
	case "SetPreferredInbound":
		v, err := arg[string](args, 0)
		if err == nil {
			err = svc.SetPreferredInbound(v)
		}
		return nil, err
	case "PanelURL":
		return svc.PanelURL(), nil
	case "SavePanelURL":
		v, err := arg[string](args, 0)
		if err == nil {
			err = svc.SavePanelURL(v)
		}
		return nil, err
	case "EnrollBrowser":
		p, _ := arg[string](args, 0)
		n, _ := arg[string](args, 1)
		go svc.EnrollBrowser(p, n)
		return nil, nil
	case "EnrollDirectPassword":
		p, _ := arg[string](args, 0)
		n, _ := arg[string](args, 1)
		u, _ := arg[string](args, 2)
		pw, _ := arg[string](args, 3)
		go svc.EnrollDirectPassword(p, n, u, pw)
		return nil, nil
	case "EnrollDirectEmailSend":
		p, _ := arg[string](args, 0)
		e, _ := arg[string](args, 1)
		go svc.EnrollDirectEmailSend(p, e)
		return nil, nil
	case "EnrollDirectEmailLogin":
		p, _ := arg[string](args, 0)
		n, _ := arg[string](args, 1)
		e, _ := arg[string](args, 2)
		c, _ := arg[string](args, 3)
		go svc.EnrollDirectEmailLogin(p, n, e, c)
		return nil, nil
	case "EnrollCode":
		p, _ := arg[string](args, 0)
		n, _ := arg[string](args, 1)
		c, _ := arg[string](args, 2)
		go svc.EnrollCode(p, n, c)
		return nil, nil
	case "Kernels":
		return svc.Kernels(), nil
	case "ResetSingBox":
		return nil, svc.ResetSingBox()
	case "InstallSingBox":
		return svc.InstallSingBox()
	case "InstallFFmpeg":
		return svc.InstallFFmpeg()
	case "InstallOpenVPN":
		return svc.InstallOpenVPN()
	case "InstallWireGuard":
		return svc.InstallWireGuard()
	case "SetProxyAllowLAN":
		v, err := arg[bool](args, 0)
		if err == nil {
			err = svc.SetProxyAllowLAN(v)
		}
		return nil, err
	case "Logout":
		return nil, svc.Logout()
	case "RDConfig":
		return svc.RDConfig(), nil
	case "RDPanelSettings":
		st, err := svc.RDPanelSettings()
		m := map[string]any{"settings": st}
		if err != nil {
			m["error"] = err.Error()
		}
		return m, nil
	case "SetRDAccessPassword":
		pw, _ := arg[string](args, 0)
		return nil, svc.SetRDAccessPassword(pw)
	case "SetRDTempCode":
		return svc.SetRDTempCode()
	case "SetRDPermissions":
		in, _ := arg[bool](args, 0)
		cb, _ := arg[bool](args, 1)
		fl, _ := arg[bool](args, 2)
		return nil, svc.SetRDPermissions(in, cb, fl)
	case "RDFilePickSend":
		if s.pickFile == nil {
			return nil, fmt.Errorf("文件选择器不可用")
		}
		path, err := s.pickFile()
		if err != nil || path == "" {
			return map[string]any{"cancelled": true}, err
		}
		return map[string]any{"path": path}, svc.RDFileSend(path)
	case "RDFileStatus":
		return svc.RDFileStatus(), nil
	case "RDReceivedFiles":
		return svc.RDReceivedFiles(), nil
	case "SetRDConfig":
		a, _ := arg[bool](args, 0)
		m, _ := arg[string](args, 1)
		return nil, svc.SetRDConfig(a, m)
	case "Pending":
		return svc.Pending(), nil
	case "RespondPending":
		id, _ := arg[string](args, 0)
		ok, _ := arg[bool](args, 1)
		return nil, svc.RespondPending(id, ok)
	case "RDHosts":
		return svc.RDHosts()
	case "ProxyGroups":
		groups, err := svc.ProxyGroups()
		m := map[string]any{"groups": groups}
		if err != nil {
			m["error"] = err.Error()
		}
		if groups == nil {
			m["groups"] = []proxy.ClashGroup{}
		}
		return m, nil
	case "ProxySelect":
		g, _ := arg[string](args, 0)
		n, _ := arg[string](args, 1)
		return nil, svc.ProxySelect(g, n)
	case "ProxyDelay":
		n, _ := arg[string](args, 0)
		return svc.ProxyDelay(n)
	case "ProxyRules":
		return svc.ProxyRules(), nil
	case "ProxyRuleAdd":
		t, _ := arg[string](args, 0)
		v, _ := arg[string](args, 1)
		a, _ := arg[string](args, 2)
		return nil, svc.ProxyRuleAdd(t, v, a)
	case "ProxyRuleDelete":
		t, _ := arg[string](args, 0)
		v, _ := arg[string](args, 1)
		a, _ := arg[string](args, 2)
		return nil, svc.ProxyRuleDelete(t, v, a)
	case "OVPNProfiles":
		names, selected := svc.OVPNProfiles()
		return map[string]any{"profiles": names, "selected": selected}, nil
	case "OVPNSelect":
		n, _ := arg[string](args, 0)
		return nil, svc.OVPNSelect(n)
	case "OVPNSave":
		n, _ := arg[string](args, 0)
		c, _ := arg[string](args, 1)
		return nil, svc.OVPNSave(n, c)
	case "OVPNDelete":
		n, _ := arg[string](args, 0)
		return nil, svc.OVPNDelete(n)
	case "RDConnect":
		u, _ := arg[string](args, 0)
		d, _ := arg[string](args, 1)
		cred, _ := arg[string](args, 2)
		return svc.RDConnect(u, d, cred)
	case "RDConnectByID":
		d, _ := arg[string](args, 0)
		cred, _ := arg[string](args, 1)
		return svc.RDConnectByID(d, cred)
	case "OpenRDViewer":
		sid, err := arg[string](args, 0)
		did, err2 := arg[string](args, 1)
		if err == nil {
			err = err2
		}
		if err != nil {
			return nil, err
		}
		return svc.OpenRDViewer(sid, did)
	case "RDViewerLog":
		msg, _ := arg[string](args, 0)
		svc.RDViewerLog(msg)
		return nil, nil
	case "CloseRDViewer":
		svc.CloseRDViewer()
		return nil, nil
	case "OpenRDSettingsPane":
		pane, _ := arg[string](args, 0)
		return nil, svc.OpenRDSettingsPane(pane)
	case "RDSessionStatus":
		id, _ := arg[string](args, 0)
		return svc.RDSessionStatus(id), nil
	case "RDEnd":
		id, _ := arg[string](args, 0)
		svc.RDEnd(id)
		return nil, nil
	case "RDHostDisconnect":
		id, _ := arg[string](args, 0)
		return nil, svc.RDHostDisconnect(id)
	case "RDDisplays":
		return svc.RDDisplays(), nil
	case "RDSessionStats":
		return svc.RDSessionStats(), nil
	case "CheckUpdate":
		return svc.CheckUpdate()
	case "UpdateInfo":
		return svc.UpdateInfo(), nil
	case "RequestUpdate":
		return nil, svc.RequestUpdate()
	case "UpdateStatus":
		return svc.UpdateStatus(), nil
	case "Settings":
		return svc.Settings(), nil
	case "SaveSettings":
		v, err := arg[appui.Settings](args, 0)
		if err == nil {
			err = svc.SaveSettings(v)
		}
		return nil, err
	case "OpenPanel":
		if s.openURL != nil {
			if u := svc.PortalURL(); strings.TrimSpace(u) != "" {
				s.openURL(u)
			}
		}
		return nil, nil
	}
	return nil, &dispatchError{method}
}

type dispatchError struct{ method string }

func (e *dispatchError) Error() string { return "unknown method " + e.method }

var (
	_ = panel.RDHost{}
	_ = rd.Config{}
)
