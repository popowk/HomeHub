package main

// Common view/owner lifecycle for native status workers. All display labels and
// paths are server-owned; outputs never contain a connection URL or credential.
import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"
)

type nativeOverview struct {
	Kind     string                  `json:"kind"`
	Sections []nativeOverviewSection `json:"sections"`
}
type nativeOverviewSection struct {
	Title  string                `json:"title"`
	Fields []nativeOverviewField `json:"fields"`
}
type nativeOverviewField struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

func statusOverview(kind, title string, fields ...nativeOverviewField) *nativeOverview {
	return &nativeOverview{kind, []nativeOverviewSection{{title, fields}}}
}
func nativeStatusField(label string, n uint64, suffix string) nativeOverviewField {
	return nativeOverviewField{label, strconv.FormatUint(n, 10) + suffix}
}
func nativeStatusMemory(label string, n uint64) nativeOverviewField {
	return nativeOverviewField{label, fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))}
}

type isolatedReadAdapter struct {
	kind     string
	reg      nativeStatusRegistration
	mu       sync.Mutex
	nextAuth time.Time
}
type isolatedReadSession struct {
	openwrt *nativeOpenWrtGrant
	pbh     *nativePBHStatusReader
	dsm     *nativeDSMSession
	timer   *time.Timer
	until   time.Time
}

func (a *isolatedReadAdapter) admitAuth() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if now.Before(a.nextAuth) {
		return false
	}
	a.nextAuth = now.Add(4 * time.Second)
	return true
}

// Caller holds the owner mutex. Remotely end only the session created by this
// worker and clear the local credential first.
func (s *nativePortalSession) retainRead(a *isolatedReadSession) {
	s.reader = a
	a.timer = time.AfterFunc(time.Until(a.until), func() {
		s.mu.Lock()
		if s.reader == a {
			s.clearRead()
		}
		s.mu.Unlock()
	})
}
func (s *nativePortalSession) clearRead() {
	a := s.reader
	s.reader = nil
	a.close()
}
func (a *isolatedReadSession) close() {
	if a == nil {
		return
	}
	if a.timer != nil {
		a.timer.Stop()
	}
	if a.openwrt != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		a.openwrt.logout(ctx)
		cancel()
	}
	if a.pbh != nil {
		a.pbh.Close()
	}
	if a.dsm != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = a.dsm.Close(ctx)
		cancel()
	}
}
func (a *isolatedReadAdapter) execute(ctx context.Context, s *nativePortalSession, in isolatedCall) isolatedResult {
	need := isolatedResult{Status: 200, State: "auth_required", Note: "请连接设备"}
	var pending *isolatedReadSession
	// Never attach an unvalidated grant. Early returns (including bad status,
	// timeout, cancellation or no suitable API) discard it before responding.
	defer func() { pending.close() }()
	if s.reader != nil && !time.Now().Before(s.reader.until) {
		s.clearRead()
	}
	switch in.Op {
	case "openwrt.logout", "pbh.logout", "dsm.logout":
		s.clearRead()
		return need
	case "openwrt.login", "pbh.login", "dsm.login":
		if s.reader != nil {
			return isolatedResult{Status: 429, State: "ready", Note: "已连接，请先断开旧会话"}
		}
		if !a.admitAuth() {
			return isolatedResult{Status: 429, State: "auth_required", Note: "已尝试连接，请稍后手动重试"}
		}
		x := &isolatedReadSession{until: time.Now().Add(15 * time.Minute)}
		var err error
		switch a.kind {
		case "openwrt":
			x.openwrt, err = newNativeOpenWrtGrant(ctx, a.reg, in.User, in.Password)
			if err == nil {
				x.until = x.openwrt.until
			}
		case "pbh":
			x.pbh, err = newNativePBHStatusReader(a.reg, in.Token)
		case "dsm":
			var auth *nativeDSMAuth
			auth, err = newNativeDSMAuth(a.reg)
			if err == nil {
				x.dsm, err = auth.Login(ctx, in.User, in.Password, in.OTP)
			}
		default:
			err = errNativeAuthInput
		}
		if err != nil {
			return readAdapterFailure(err)
		}
		pending = x
		if ctx.Err() != nil {
			return isolatedResult{Status: 502, State: "unreachable", Note: "已取消连接"}
		}
	case "openwrt.open", "pbh.open", "dsm.open", "dsm.folders":
		if s.reader == nil {
			return need
		}
	default:
		return isolatedResult{Status: 400, Note: "设备不支持该操作"}
	}
	current := s.reader
	if pending != nil {
		current = pending
	}
	if current == nil {
		return need
	}
	ret := isolatedResult{Status: 200, State: "ready"}
	var e error
	if x := current.openwrt; x != nil {
		var v nativeOpenWrtStatus
		v, e = x.reader.Status(ctx)
		if e == nil {
			ret.Overview = statusOverview(a.kind, "系统状态", nativeStatusField("运行时长", v.UptimeSeconds, " 秒"), nativeStatusMemory("总内存", v.MemoryTotalBytes), nativeStatusMemory("空闲内存", v.MemoryFreeBytes))
		}
	} else if x := current.pbh; x != nil {
		var v nativePBHStatus
		v, e = x.Status(ctx)
		if e == nil {
			fields := []nativeOverviewField{nativeStatusField("运行时长", v.UptimeSeconds, " 秒")}
			if v.Version != "" {
				fields = append(fields, nativeOverviewField{"版本", v.Version})
			}
			ret.Overview = statusOverview(a.kind, "运行状态", fields...)
		}
	}
	if x := current.dsm; x != nil {
		offset := 0
		if in.Op == "dsm.folders" {
			var er error
			offset, er = strconv.Atoi(in.Offset)
			if er != nil || strconv.Itoa(offset) != in.Offset {
				return readAdapterFailure(errDSMPage)
			}
		}
		// A root read on connect/open confirms the authorized registered DSM
		// supports the listing. Only a dsm.folders request returns names.
		var data nativeDSMPage
		data, e = x.Folders(ctx, in.Folder, offset, dsmMaxPage)
		if e == nil {
			ret.Overview = statusOverview(a.kind, "文件目录", nativeOverviewField{"授权范围", "当前账户可见目录"})
			if in.Op == "dsm.folders" {
				ret.Folders = &data
			}
		}
	}
	if e != nil {
		if pending == nil && (errors.Is(e, errNativeStatusAuth) || errors.Is(e, errNativeStatusDenied) || errors.Is(e, errNativeStatusBusy) || errors.Is(e, errNativeStatusMissing)) {
			s.clearRead()
		}
		return readAdapterFailure(e)
	}
	if ctx.Err() != nil {
		return isolatedResult{Status: 502, State: "unreachable", Note: "已取消连接"}
	}
	if pending != nil {
		s.retainRead(pending)
		pending = nil
	}
	return ret
}
func readAdapterFailure(e error) isolatedResult {
	switch {
	case errors.Is(e, errNativeAuthInput), errors.Is(e, errDSMPage), errors.Is(e, errDSMFolder):
		return isolatedResult{Status: 400, Note: "操作参数无效"}
	case errors.Is(e, errDSMOTPRequired), errors.Is(e, errDSMOTPRejected):
		return isolatedResult{Status: 409, State: "otp_required", Note: "请输入设备当前动态验证码"}
	case errors.Is(e, errNativeStatusAuth):
		return isolatedResult{Status: 409, State: "auth_required", Note: "设备需要重新授权"}
	case errors.Is(e, errNativeStatusDenied):
		return isolatedResult{Status: 403, State: "auth_required", Note: "设备拒绝授权或不允许读取"}
	case errors.Is(e, errNativeStatusMissing):
		return isolatedResult{Status: 409, State: "unsupported", Note: "设备没有所需的只读接口"}
	case errors.Is(e, errNativeStatusBusy):
		return isolatedResult{Status: 429, State: "auth_required", Note: "设备要求暂停，请稍后手动重试"}
	default:
		return isolatedResult{Status: 502, State: "unreachable", Note: "设备连接或响应异常"}
	}
}
