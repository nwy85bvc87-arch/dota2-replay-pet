package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

//go:embed assets/report.html
var reportHTML string

func (s *services) finishAnalysis(ctx context.Context, r *report, cfg modelConfig, path string, update progress) (string, error) {
	status := "分析完成 · 已生成报告。"
	var reviewErr error
	if r.canCoach() && cfg.Key != "" {
		update("正在生成 AI 点评，结束后打开复盘报告…")
		reviewErr = applyCoaching(ctx, r, cfg, update)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if reviewErr != nil {
			r.CoachingNotice = "本次 AI 点评未完成。 " + reviewErr.Error() + " 可在程序中选择「生成／重试 AI 点评」。"
		} else {
			r.CoachingNotice = ""
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	s.addArtwork(ctx, r, update)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	update("正在生成复盘报告…")
	if err := writeReport(path, r); err != nil {
		return "", problem("disk", "无法写入本机报告。")
	}
	switch {
	case reviewErr != nil:
		status = "已生成数据报告。AI 点评未完成。 " + reviewErr.Error()
	case r.Party != nil && len(r.Party.Details) == 2:
		status = "已生成开黑对照报告。"
	case r.Party != nil:
		status = strings.TrimSpace(fmt.Sprintf("已匹配 %d 名开黑成员。%s %s", len(r.Party.Slots), r.CoachingNotice, r.Notice))
	case r.MySlot == nil:
		status = strings.TrimSpace(r.Identity + " " + r.Notice)
	case r.Notice != "":
		status = r.Notice
	case r.Review != nil:
		status = "分析完成 · AI 点评与复盘报告已生成。"
	}
	return status, nil
}

type reportPlayer struct {
	player
	HeroName      string
	Participation *int
}

func writeReport(path string, r *report) error {
	var players []reportPlayer
	for _, p := range r.Players {
		players = append(players, reportPlayer{p, heroName(p.Hero, p.HeroCode), r.participation(p)})
	}
	type htmlEvent struct {
		T, ID                       int
		Kind, Actor, Target, Detail string
		Team                        int
		Personal                    bool
	}
	me := r.me()
	targetHeroes := make(map[string]bool)
	if me != nil && me.HeroCode != "" {
		targetHeroes[me.HeroCode] = true
	}
	if r.Party != nil && len(r.Party.Scores) >= 2 {
		for _, row := range []partyScore{r.Party.Scores[0], r.Party.Scores[len(r.Party.Scores)-1]} {
			if p := r.playerAt(row.Slot); p != nil && p.HeroCode != "" {
				targetHeroes[p.HeroCode] = true
			}
		}
	}
	var events []htmlEvent
	for _, e := range r.Events {
		if e.T < 0 || e.T > r.Duration {
			continue
		}
		personal := targetHeroes[e.Actor] || targetHeroes[e.Target]
		if !personal && e.Kind != "kill" && e.Kind != "objective" && e.Kind != "buyback" && e.Kind != "rune" {
			continue
		}
		events = append(events, htmlEvent{e.T, e.ID, e.Kind, labelCode(e.Actor), labelCode(e.Target), labelCode(e.Detail), e.Team, personal})
	}
	type chartPoint struct {
		T         int
		Gold, XP  *int
		NetBySlot map[int]int `json:",omitempty"`
		XPBySlot  map[int]int `json:",omitempty"`
	}
	var curve []chartPoint
	for _, s := range r.Samples {
		if s.T >= 0 && s.T <= r.Duration {
			curve = append(curve, chartPoint{s.T, s.Gold, s.XP, s.NetBySlot, s.XPBySlot})
		}
	}
	view := struct {
		*report
		Players    []reportPlayer
		Events     []htmlEvent
		Samples    []chartPoint
		Weights    []int
		Dimensions []string
	}{r, players, events, curve, weights, dimensions}
	body, err := json.Marshal(view)
	if err != nil {
		return err
	}
	const marker = "<!--REPORT_JSON-->"
	before, after, ok := strings.Cut(reportHTML, marker)
	if !ok {
		return fmt.Errorf("report template missing data marker")
	}
	return atomicFile(path, func(f *os.File) error {
		if _, err := io.WriteString(f, before); err != nil {
			return err
		}
		if _, err := f.Write(body); err != nil {
			return err
		}
		_, err := io.WriteString(f, after)
		return err
	})
}
