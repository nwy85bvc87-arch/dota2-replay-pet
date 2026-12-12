package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type steamReplaySource struct {
	base *url.URL
	key  func() (string, error)
	http *http.Client
}

func steamGCBase(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, problem("gc-config", "请输入 Steam GC 服务的完整地址，地址中不能含凭据、查询参数或片段。")
	}
	host := u.Hostname()
	local := strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return nil, problem("gc-config", "远程 Steam GC 服务须使用 HTTPS。本机服务可使用 http://127.0.0.1:5700。")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	return u, nil
}

func newSteamReplaySource(base *url.URL, key func() (string, error)) *steamReplaySource {
	return &steamReplaySource{base: base, key: key, http: &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// Only the locator is used. The parsed demo still verifies the match and player identities.
func (s *steamReplaySource) locate(ctx context.Context, m *matchDetails) error {
	key, err := s.key()
	if err != nil || key == "" {
		return problem("gc-config", "读取 Steam GC 凭据失败，请在「设置 → 录像」中重新保存。")
	}
	id := strconv.FormatUint(m.ID, 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base.JoinPath("match", id).String(), nil)
	if err != nil {
		return problem("gc-config", "Steam GC 服务地址无法使用，请检查录像设置。")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := s.http.Do(req)
	if err != nil {
		return networkError(ctx, err, "Steam GC 服务")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return problem("gc-auth", "Steam GC 拒绝认证，请核对录像设置中的服务密钥。")
	case http.StatusNotFound:
		return problem("gc-not-found", "Steam GC 未查到这场比赛。")
	case http.StatusTooManyRequests:
		return problem("gc-rate", "Steam GC 查询额度暂时用完，请稍后重试。")
	default:
		return problem("gc-unavailable", fmt.Sprintf("Steam GC 查询失败（HTTP %d）。", res.StatusCode))
	}
	var reply struct {
		Match struct {
			ID      json.Number `json:"match_id"`
			Cluster uint32      `json:"cluster"`
			Salt    uint32      `json:"replay_salt"`
			State   *int        `json:"replay_state"`
		} `json:"match"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 512<<10)).Decode(&reply); err != nil || reply.Match.ID.String() != id {
		return problem("gc-response", "Steam GC 返回的录像元数据无效或比赛编号不一致。")
	}
	found := reply.Match
	if found.State != nil && (*found.State == 1 || *found.State == 2) {
		m.ReplayState = found.State
		return nil
	}
	if found.Cluster == 0 || found.Salt == 0 {
		return problem("gc-replay", "Steam GC 暂无这场比赛的录像地址。")
	}
	m.Cluster, m.ReplaySalt, m.ReplayState = found.Cluster, found.Salt, found.State
	fillReplayAddress(m)
	return nil
}
