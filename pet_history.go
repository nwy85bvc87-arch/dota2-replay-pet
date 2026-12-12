package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func lastResultName(account uint64) string {
	return fmt.Sprintf("last-result-%d.json", account)
}

func isLastResultFile(name string) bool {
	stem, prefixed := strings.CutPrefix(name, "last-result-")
	id, suffixed := strings.CutSuffix(stem, ".json")
	account, err := strconv.ParseUint(id, 10, 64)
	return prefixed && suffixed && err == nil && account != 0 && normalizeAccount(account) == account && name == lastResultName(account)
}

func completePetResult(result *petResult) bool {
	score := result.Score
	return score != nil && score.Match != 0 && (score.Team == radiant || score.Team == dire) &&
		score.valid(score.Match, score.Team) && validatePetComments(score, result.Comments) == nil
}

// The caller holds the shared application cache lock, as for the score and
// review writes. A failed analysis does not replace the last complete result.
func (e petEngine) saveLastResult(account uint64, result *petResult) {
	if account != 0 && completePetResult(result) {
		_ = saveJSON(filepath.Join(e.service.cache, lastResultName(account)), result)
	}
}

func (e petEngine) lastResult(ctx context.Context, account uint64, c modelConfig) (*petResult, error) {
	if account == 0 {
		return nil, problem("input", "请先在设置中保存 Steam 好友码。")
	}
	lock, err := lockApplicationCache(e.service.cache, false)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	var result petResult
	if readJSON(filepath.Join(e.service.cache, lastResultName(account)), &result) == nil && completePetResult(&result) {
		result.Cached = true
		return &result, nil
	}
	// Older versions wrote the scores and model comments independently.
	// Find the most recent complete pair matching the configured model.
	entries, err := os.ReadDir(e.service.cache)
	if err != nil {
		return nil, problem("disk", "无法读取本机缓存。")
	}
	var newest time.Time
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id, err := matchInput(entry.Name())
		if err != nil || !entry.IsDir() {
			continue
		}
		dir := e.matchDir(id)
		for _, team := range []int{radiant, dire} {
			score := &scoreTeam{}
			if readJSON(scoreCacheFile(dir, team), score) != nil || !score.valid(id, team) {
				continue
			}
			ownsResult := false
			for _, player := range score.Players {
				ownsResult = ownsResult || normalizeAccount(player.Account) == account
			}
			if !ownsResult {
				continue
			}
			path := e.reviewCacheFile(score, c)
			info, err := os.Stat(path)
			if err != nil || !info.ModTime().After(newest) {
				continue
			}
			var comments []petComment
			if readJSON(path, &comments) == nil && validatePetComments(score, comments) == nil {
				newest, result = info.ModTime(), petResult{Score: score, Comments: comments, Cached: true}
			}
		}
	}
	if result.Score == nil {
		return nil, problem("history", "还没有可查看的完整结算。分析完一场比赛后，这里就能直接回看。")
	}
	dir := e.matchDir(result.Score.Match)
	var replay replayData
	if readJSON(replayCacheFile(dir), &replay) != nil || replay.Match != result.Score.Match || replay.Schema != replaySchema {
		replay = replayData{}
	}
	var meta matchDetails
	if readJSON(filepath.Join(dir, "opendota.json"), &meta) != nil || meta.ID != result.Score.Match {
		meta = matchDetails{}
	}
	result.Names = replayDisplayNames(result.Score, &replay, &meta)
	return &result, nil
}
