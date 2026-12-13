//go:build windows

package main

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

const (
	recentPageSize   = 6
	btnRecentRowBase = 420
)

func (p *petWindow) recentPanel() {
	w, h := p.panel.width, p.panel.height
	p.settingsLabel(fieldTitle, petPanelTitle("recent"), 62, 18, w-134, 30, 20, 700)
	p.control(btnClose, "关闭", w-76, 17, 53, 30)
	for row := range recentPageSize {
		p.control(btnRecentRowBase+row, "", 25, 65+row*39, w-50, 34)
	}
	p.control(btnRecentRefresh, "刷新", 27, 305, 72, 29)
	p.control(btnRecentPrev, "上一页", w-239, 305, 65, 29)
	p.settingsLabel(fieldRecentPage, "", w-160, 309, 53, 24, 13, 500)
	p.control(btnRecentNext, "下一页", w-92, 305, 65, 29)
	p.settingsLabel(fieldStatus, "", 26, h-28, w-52, 25, 13, 500)
	p.updateRecentPanel()
}

func recentMatchLabel(m recentMatch) string {
	date := "时间未知"
	if m.Start > 0 {
		date = time.Unix(m.Start, 0).Local().Format("01-02 15:04")
	}
	team := slotTeam(m.Slot)
	if !validPetSlot(m.Slot, team) {
		team = 0
	}
	hero := "英雄未知"
	if m.Hero > 0 {
		hero = heroName(m.Hero, "")
	}
	return fmt.Sprintf("%s  ·  %s  ·  %s  ·  %d/%d/%d  ·  #%d",
		date, hero, resultText(m.RadiantWin, team), m.K, m.D, m.A, m.ID)
}

func (p *petWindow) updateRecentPanel() {
	q := &p.panel
	pages := max(1, (len(q.recent)+recentPageSize-1)/recentPageSize)
	q.recentPage = min(max(0, q.recentPage), pages-1)
	for row := range recentPageSize {
		handle := q.fields[btnRecentRowBase+row]
		i := q.recentPage*recentPageSize + row
		if i >= len(q.recent) {
			w32("ShowWindow", handle, 0)
			continue
		}
		w32("SetWindowTextW", handle, addr(utf16(recentMatchLabel(q.recent[i]))))
		w32("ShowWindow", handle, 4)
		w32("EnableWindow", handle, boolWord(!p.panelBusy))
	}
	w32("EnableWindow", q.fields[btnRecentRefresh], boolWord(!p.panelBusy))
	w32("EnableWindow", q.fields[btnRecentPrev], boolWord(!p.panelBusy && q.recentPage > 0))
	w32("EnableWindow", q.fields[btnRecentNext], boolWord(!p.panelBusy && q.recentPage+1 < pages))
	label := ""
	if len(q.recent) > 0 {
		label = fmt.Sprintf("%d / %d", q.recentPage+1, pages)
	}
	w32("SetWindowTextW", q.fields[fieldRecentPage], addr(utf16(label)))
}

func boolWord(value bool) uintptr {
	if value {
		return 1
	}
	return 0
}

func (p *petWindow) refreshRecent() {
	if p.panel.page != "recent" || p.panelBusy || p.busy || p.reviewBusy {
		return
	}
	account := p.cfg.Account
	if account == 0 {
		p.panelStatus("请先在设置中保存 Steam 好友码。")
		return
	}
	p.panelBusy = true
	p.updateRecentPanel()
	p.panelStatus("正在查询 OpenDota 近期比赛……")
	ctx, job := p.nextJob()
	hwnd := p.panel.hwnd
	go func() {
		rows, err := p.engine.service.recent(ctx, account)
		slices.SortStableFunc(rows, func(a, b recentMatch) int { return cmp.Compare(b.Start, a.Start) })
		known := make(map[uint64]bool, len(rows))
		valid := rows[:0]
		for _, row := range rows {
			if row.ID != 0 && row.ID < 1_000_000_000_000 && !known[row.ID] {
				known[row.ID] = true
				valid = append(valid, row)
			}
		}
		p.send(petJob{id: job, done: func() {
			p.endJob()
			p.panelBusy = false
			if p.panel.hwnd != hwnd || p.panel.page != "recent" || p.cfg.Account != account {
				return
			}
			if err != nil {
				p.panelStatus(err.Error())
			} else {
				p.panel.recent, p.panel.recentPage = valid, 0
				if len(valid) == 0 {
					p.panelStatus("暂无可选的近期比赛。活动模式已过滤。")
				} else {
					p.panelStatus(fmt.Sprintf("%d 场比赛 · 选择一场开始复盘", len(valid)))
				}
			}
			p.updateRecentPanel()
		}})
	}()
}

func (p *petWindow) recentCommand(id int) bool {
	switch {
	case id == btnRecentRefresh:
		p.refreshRecent()
	case id == btnRecentPrev || id == btnRecentNext:
		if !p.panelBusy {
			if id == btnRecentPrev {
				p.panel.recentPage--
			} else {
				p.panel.recentPage++
			}
			p.updateRecentPanel()
		}
	case id >= btnRecentRowBase && id < btnRecentRowBase+recentPageSize:
		row := p.panel.recentPage*recentPageSize + id - btnRecentRowBase
		if !p.panelBusy && row < len(p.panel.recent) {
			p.start(p.panel.recent[row].ID)
		}
	default:
		return false
	}
	return true
}

func (p *petWindow) openLastResult() {
	if p.panelBusy || p.busy || p.reviewBusy {
		return
	}
	p.menu = false
	p.closePanel()
	p.lastAction = time.Now()
	account := p.cfg.Account
	model := modelConfig{Base: p.cfg.Base, Model: p.cfg.Model}
	p.notify("正在读取上次结算……")
	p.panelBusy = true
	ctx, job := p.nextJob()
	go func() {
		result, err := p.engine.lastResult(ctx, account, model)
		p.send(petJob{id: job, done: func() {
			p.endJob()
			p.panelBusy = false
			if err != nil {
				p.notify(err.Error())
				return
			}
			p.result, p.reviewErr = result, nil
			p.match = result.Score.Match
			p.showCachedReveal(true)
		}})
	}()
}

func (p *petWindow) showCachedReveal(settled bool) {
	p.closePanel()
	p.menu = false
	now := time.Now()
	start := now
	if settled {
		start = now.Add(-revealDuration)
	}
	p.machine.reset(revealing, start)
	p.announceState(start)
	if settled {
		p.revealCue = len(revealSoundCues)
	}
	p.timer(33)
	p.render(now, true)
}
