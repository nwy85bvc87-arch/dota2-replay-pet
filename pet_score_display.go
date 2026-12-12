package main

import (
	"fmt"
	"regexp"
	"strings"
)

const scoreDetailsLabel = "评分详情"

func publicRoleSource(p scoredPlayer) string {
	switch strings.ToLower(strings.TrimSpace(p.PositionSource)) {
	case "opendota position_est":
		return fmt.Sprintf("OpenDota 推定为 %d 号位", p.Position)
	case "录像 10:00 队内净资产前三名":
		return "录像推定为核心（10:00 队内净资产前三）"
	case "录像 10:00 队内净资产后两名":
		return "录像推定为辅助（10:00 队内净资产后两名）"
	case "职责证据不足":
		return "职责证据不足"
	}
	if p.Position >= 1 && p.Position <= 5 {
		return fmt.Sprintf("比赛数据推定为 %d 号位", p.Position)
	}
	return "职责依据未记录"
}

var (
	rawPositionAssignment = regexp.MustCompile("(?i)`?\\bposition_?est(?:imate)?`?\\s*[:=：]\\s*([1-5])\\b")
	scoreTextToken        = regexp.MustCompile("`?[A-Za-z][A-Za-z0-9]*(?:_[A-Za-z0-9]+)*`?")
)

// Only clean the text at the display boundary. The model output and the
// stored evidence remain available to the existing scoring and cache logic.
func publicScoreText(text string) string {
	text = rawPositionAssignment.ReplaceAllString(text, "推定为 ${1} 号位")
	return scoreTextToken.ReplaceAllStringFunc(text, func(raw string) string {
		token := strings.Trim(raw, "`")
		switch strings.ToLower(strings.ReplaceAll(token, "_", "")) {
		case "positionest", "positionestimate":
			return "号位推定"
		case "rolesource", "positionsource":
			return "职责推定来源"
		case "lanepos", "lanerole", "lanepositions":
			return "分路记录"
		case "firsttennet":
			return "10:00 净资产"
		case "firsttenxp":
			return "10:00 经验"
		case "firsttenlh":
			return "10:00 补刀"
		case "netbyslot", "networth":
			return "净资产"
		case "goldt", "radiantgoldadv":
			return "经济走势"
		case "xpt", "radiantxpadv":
			return "经验走势"
		case "towerdamage":
			return "建筑伤害"
		case "recordedfacts", "recordedevents", "reviewdata", "fact":
			return "录像记录"
		case "gametime":
			return "比赛时间"
		case "playerslot", "slot":
			return "席位"
		case "accountid", "steamid":
			return "玩家账号"
		case "matchid":
			return "比赛编号"
		}
		if strings.Contains(token, "_") {
			return "录像记录"
		}
		return raw
	})
}
