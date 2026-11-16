package websocket

import (
	"log"
	"time"

	"beauty-game/internal/models"
	"beauty-game/internal/services"
)

// questionPayload 組出 NEW_QUESTION 的內容
func (h *Hub) questionPayload(room *models.Room, q models.Question) map[string]any {
	if room.InPractice {
		q = room.PracticeQuestionData()
	}

	return map[string]any{
		"isPractice":      room.InPractice,
		"roomId":          room.ID,
		"questionId":      q.ID,
		"text":            q.Text,
		"category":        q.Category,
		"difficulty":      q.Difficulty,
		"credit":          q.Credit,
		"mode":            room.Mode,
		"questionIndex":   room.CurrentQuestion,
		"questionNum":     room.CurrentQuestion + 1,
		"practiceEnabled": room.PracticeEnabled,
		"totalQuestions":  len(room.Questions),
		"timeLimit":       room.QuestionTimeLimit,
		"timeLeft":        room.TimeLeft,
	}
}

// startRound 廣播新題目並啟動倒數
func (h *Hub) startRound(room *models.Room) {
	if room.InPractice {
		log.Printf("🎈 房間 %s 進入試玩回合", room.ID)
		h.BroadcastToRoom(room.ID, "NEW_QUESTION", h.questionPayload(room, room.PracticeQuestionData()))
		// 試玩不倒數，房主按下開始才進正式題
		return
	}

	q, ok := room.CurrentQuestionData()
	if !ok {
		h.finishGame(room)
		return
	}

	log.Printf("📸 房間 %s 第 %d 題：%s", room.ID, room.CurrentQuestion+1, q.Text)
	h.BroadcastToRoom(room.ID, "NEW_QUESTION", h.questionPayload(room, q))

	go h.runRoundTimer(room, room.RoundSeq)
}

// runRoundTimer 每秒推一次倒數；房間換題後 seq 對不上就自動結束
func (h *Hub) runRoundTimer(room *models.Room, seq int) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for range ticker.C {
		timeLeft, expired, stale := h.gameService.Tick(room, seq)
		if stale {
			return
		}

		h.BroadcastToRoom(room.ID, "TIMER_UPDATE", map[string]any{
			"roomId":        room.ID,
			"questionIndex": room.CurrentQuestion,
			"timeLeft":      timeLeft,
		})

		if expired {
			h.closeRound(room, "時間到！")
			return
		}
	}
}

// closeRound 收桌並進入評選階段
func (h *Hub) closeRound(room *models.Room, reason string) {
	if room.Status != models.RoomStatusShooting {
		return
	}

	photos, voting := h.gameService.CloseRound(room)

	h.BroadcastToRoom(room.ID, "ROUND_CLOSED", map[string]any{
		"roomId":        room.ID,
		"questionIndex": room.CurrentQuestion,
		"reason":        reason,
		"photos":        photos,
		"totalPhotos":   len(photos),
		"voting":        voting,
	})

	// 一張都沒有就沒得選，直接進下一題
	if len(photos) == 0 {
		h.skipAndAdvance(room)
		return
	}

	if voting {
		h.BroadcastToRoom(room.ID, "VOTING_STARTED", map[string]any{
			"roomId":        room.ID,
			"questionIndex": room.CurrentQuestion,
			"photos":        photos,
			"timeLeft":      room.VoteSeconds,
			"voteCounts":    h.gameService.VoteCounts(room),
		})
		go h.runVoteTimer(room, h.gameService.Seq(room))
	}
}

// runVoteTimer 投票倒數，每秒推一次 TIMER_UPDATE；到點就依票數公布結果
func (h *Hub) runVoteTimer(room *models.Room, seq int) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for range ticker.C {
		timeLeft, expired, stale := h.gameService.TickStatus(room, seq, models.RoomStatusVoting)
		if stale {
			return
		}

		h.BroadcastToRoom(room.ID, "TIMER_UPDATE", map[string]any{
			"roomId":        room.ID,
			"questionIndex": room.CurrentQuestion,
			"timeLeft":      timeLeft,
		})

		if expired {
			h.finishVoting(room)
			return
		}
	}
}

// handleEndVoting 房主提前結束投票
func (c *Client) handleEndVoting() {
	room, ok := c.requireHostRoom()
	if !ok {
		return
	}
	if room.Status != models.RoomStatusVoting {
		c.sendError("NOT_VOTING", "現在不是投票時間")
		return
	}
	c.hub.finishVoting(room)
}

// finishVoting 依票數公布結果；沒人投票就當作這題沒有得獎者
func (h *Hub) finishVoting(room *models.Room) {
	h.gameService.Lock()
	if room.Status != models.RoomStatusVoting {
		h.gameService.Unlock()
		return
	}
	h.gameService.Unlock()

	result, scores, ok := h.gameService.ApplyVotes(room)
	if !ok {
		h.skipAndAdvance(room)
		return
	}

	h.BroadcastToRoom(room.ID, "ROUND_RESULT", map[string]any{
		"roomId":        room.ID,
		"questionIndex": result.QuestionIndex,
		"questionText":  result.QuestionText,
		"winners":       result.Winners,
		"groupBonus":    result.GroupBonus,
		"scores":        scores,
		"empty":         false,
		"autoNextSec":   room.ResultSeconds,
		"byVote":        true,
	})
	h.scheduleAutoAdvance(room)
}

// handleCastVote 玩家投票（targetPlayerId 空字串 = 收回）
func (c *Client) handleCastVote(data any) {
	if c.RoomID == "" || c.IsHost {
		c.sendError("NOT_PLAYER", "只有玩家可以投票")
		return
	}
	var req struct {
		TargetPlayerID string `json:"targetPlayerId"`
	}
	if err := decode(data, &req); err != nil {
		c.sendError("BAD_PAYLOAD", "投票參數格式錯誤")
		return
	}
	room, err := c.hub.roomService.GetRoom(c.RoomID)
	if err != nil {
		c.sendError("ROOM_NOT_FOUND", "房間已經不存在了")
		return
	}

	counts, err := c.hub.gameService.CastVote(room, c.PlayerID, req.TargetPlayerID)
	if err != nil {
		c.sendError("VOTE_FAILED", err.Error())
		return
	}

	c.sendMessage("VOTE_ACCEPTED", map[string]any{"targetPlayerId": req.TargetPlayerID})
	c.hub.BroadcastToRoom(room.ID, "VOTES_UPDATED", map[string]any{
		"roomId":     room.ID,
		"voteCounts": counts,
	})
}

// skipAndAdvance 本題沒有得獎者（沒人投稿，或房主選「這題都不選」）：
// 記一筆空的結果後直接進下一題，不停在「這題沒有選出得獎者」的畫面等房主再按一次。
// 仍然先送 empty 的 ROUND_RESULT，讓前端同步分數與歷史。
func (h *Hub) skipAndAdvance(room *models.Room) {
	result := h.gameService.SkipRound(room)
	h.BroadcastToRoom(room.ID, "ROUND_RESULT", map[string]any{
		"roomId":        room.ID,
		"questionIndex": result.QuestionIndex,
		"questionText":  result.QuestionText,
		"winners":       result.Winners,
		"groupBonus":    0,
		"scores":        h.gameService.Leaderboard(room),
		"empty":         true,
	})

	h.advance(room)
}

// advance 釋放本題照片後換下一題，沒有下一題就結算
func (h *Hub) advance(room *models.Room) {
	// 一定要在 NextRound 之前做：它會把 RoundPhotos 清空，之後就找不到要刪哪些了
	h.releaseRoundPhotos(room)

	if !h.gameService.NextRound(room) {
		h.finishGame(room)
		return
	}

	h.startRound(room)
}

// releaseRoundPhotos 釋放上一題的非得獎照片。
//
// 換題時只把 room.RoundPhotos 這個列表清空是不夠的 —— 照片實體還留在照片庫裡，
// 整場遊戲累積下來會把每間房的配額（預設 300 張 / 80MB）吃光，之後玩家上傳會
// 直接收到「這個房間的照片已達上限」。20 人玩到第 15 題左右就會發生。
//
// 得獎照片要留著，結算頁的照片牆靠它們；其餘的當下已經沒有畫面在用了。
func (h *Hub) releaseRoundPhotos(room *models.Room) int {
	keep := make(map[string]bool)
	for _, result := range room.History {
		for _, winner := range result.Winners {
			keep[winner.PhotoID] = true
		}
	}

	freed := 0
	for _, photo := range room.RoundPhotos {
		if !keep[photo.PhotoID] && h.photoStore.Delete(photo.PhotoID) {
			freed++
		}
	}

	if freed > 0 {
		log.Printf("🧽 房間 %s 釋放第 %d 題的 %d 張未得獎照片", room.ID, room.CurrentQuestion+1, freed)
	}
	return freed
}

// finishGame 結束整場並送出最終排行榜
func (h *Hub) finishGame(room *models.Room) {
	h.releaseRoundPhotos(room)
	scores := h.gameService.FinishGame(room)

	h.BroadcastToRoom(room.ID, "GAME_FINISHED", map[string]any{
		"roomId":         room.ID,
		"scores":         scores,
		"history":        room.History,
		"totalQuestions": len(room.Questions),
	})

	log.Printf("🏁 房間 %s 遊戲結束", room.ID)
}

// ─── 房主操作 ────────────────────────────────────────────

func (c *Client) handleStartGame() {
	room, ok := c.requireHostRoom()
	if !ok {
		return
	}

	if len(room.Players) == 0 {
		c.sendError("NO_PLAYERS", "還沒有玩家加入")
		return
	}

	if err := c.hub.gameService.StartGame(room); err != nil {
		c.sendError("START_FAILED", err.Error())
		return
	}

	c.hub.BroadcastToRoom(room.ID, "GAME_STARTED", map[string]any{
		"roomId":         room.ID,
		"mode":           room.Mode,
		"totalQuestions": len(room.Questions),
		// 玩家手機要知道這場是不是投票模式，才會出現「拍照／投票」分頁
		"voteMode":       room.VoteMode,
		"voteCandidates": room.VoteCandidates,
		"voteSeconds":    room.VoteSeconds,
	})

	c.hub.startRound(room)
}

func (c *Client) handleEndShooting() {
	room, ok := c.requireHostRoom()
	if !ok {
		return
	}

	// 試玩沒有評選，直接進正式第 1 題
	if room.InPractice {
		c.handleEndPractice()
		return
	}

	c.hub.closeRound(room, "房主提前結束拍照")
}

// handleEndPractice 結束試玩，正式開賽
func (c *Client) handleEndPractice() {
	room, ok := c.requireHostRoom()
	if !ok {
		return
	}

	if err := c.hub.gameService.EndPractice(room); err != nil {
		c.sendError("NOT_PRACTICE", err.Error())
		return
	}

	// 試玩的照片留著沒有意義，直接釋放記憶體
	c.hub.photoStore.PurgeRoom(room.ID)
	c.hub.BroadcastToRoom(room.ID, "PRACTICE_ENDED", map[string]any{"roomId": room.ID})
	c.hub.startRound(room)
}

func (c *Client) handlePickWinners(data any) {
	room, ok := c.requireHostRoom()
	if !ok {
		return
	}

	var req struct {
		PhotoIDs []string `json:"photoIds"`
	}
	if err := decode(data, &req); err != nil {
		c.sendError("BAD_PAYLOAD", "評選參數格式錯誤")
		return
	}

	result, scores, err := c.hub.gameService.ApplyWinners(room, req.PhotoIDs)
	if err != nil {
		c.sendError("PICK_FAILED", err.Error())
		return
	}

	c.hub.BroadcastToRoom(room.ID, "ROUND_RESULT", map[string]any{
		"roomId":        room.ID,
		"questionIndex": result.QuestionIndex,
		"questionText":  result.QuestionText,
		"winners":       result.Winners,
		"groupBonus":    result.GroupBonus,
		"scores":        scores,
		"empty":         false,
		"autoNextSec":   room.ResultSeconds,
	})

	c.hub.scheduleAutoAdvance(room)
}

// scheduleAutoAdvance 公布得獎後停 ResultSeconds 秒自動進下一題。
// 房主在這之前先按了「下一題」的話，ClaimAdvance 會讓這個計時器什麼都不做。
func (h *Hub) scheduleAutoAdvance(room *models.Room) {
	if room.ResultSeconds <= 0 {
		return
	}
	seq := h.gameService.Seq(room)
	time.AfterFunc(time.Duration(room.ResultSeconds)*time.Second, func() {
		if h.gameService.ClaimAdvance(room, seq) {
			h.advance(room)
		}
	})
}

func (c *Client) handleSkipRound() {
	room, ok := c.requireHostRoom()
	if !ok {
		return
	}

	// 拍照中、投票中、評選中都能跳過這一題；試玩不算題目，要用「結束試玩」
	switch {
	case room.InPractice:
		c.sendError("IN_PRACTICE", "試玩回合請按「結束試玩」")
		return
	case room.Status != models.RoomStatusJudging &&
		room.Status != models.RoomStatusShooting &&
		room.Status != models.RoomStatusVoting:
		c.sendError("NOT_JUDGING", "現在不能跳過")
		return
	}

	// SkipRound 會把狀態改成公布結果，還在跑的拍照／投票倒數下一次 tick 就會自己停掉
	c.hub.skipAndAdvance(room)
}

func (c *Client) handleNextQuestion() {
	room, ok := c.requireHostRoom()
	if !ok {
		return
	}

	if room.Status == models.RoomStatusShooting {
		c.sendError("STILL_SHOOTING", "這題還在拍照中")
		return
	}
	// 結果畫面上自動計時可能剛好搶先換題了，這時房主這一按就不該再跳一題
	if room.Status == models.RoomStatusRoundResult && !c.hub.gameService.ClaimAdvance(room, -1) {
		return
	}

	c.hub.advance(room)
}

func (c *Client) handleResetToLobby() {
	room, ok := c.requireHostRoom()
	if !ok {
		return
	}

	c.hub.gameService.ResetToLobby(room)
	c.hub.photoStore.PurgeRoom(room.ID)
	// 隨機出題的房間換一批沒玩過的題目，不然「再來一局」會是一模一樣的題目
	c.hub.roomService.MarkPlayedAndRedraw(room.ID)

	c.hub.BroadcastToRoom(room.ID, "ROOM_RESET_TO_LOBBY", map[string]any{
		"roomId":         room.ID,
		"totalQuestions": len(room.Questions),
		"questions":      room.Questions,
		"players":        room.PlayerList(),
		"introEnabled":   room.IntroEnabled,
	})
}

// handleGameIntro 主畫面播玩法說明時的翻頁轉播。說明是主畫面自己在播（房間還在大廳），
// 伺服器不存狀態，只把目前頁次轉給玩家手機，讓手機顯示「請看大螢幕」
func (c *Client) handleGameIntro(data any) {
	room, ok := c.requireHostRoom()
	if !ok {
		return
	}

	var req struct {
		Active bool   `json:"active"`
		Page   int    `json:"page"`
		Total  int    `json:"total"`
		Title  string `json:"title"`
	}
	if err := decode(data, &req); err != nil {
		c.sendError("BAD_PAYLOAD", "說明參數格式錯誤")
		return
	}
	// 遊戲開始後就不該再有說明；遲到的翻頁訊息直接丟掉，免得蓋住玩家的拍照畫面
	if room.Status != models.RoomStatusWaiting {
		return
	}
	if req.Total < 1 || req.Total > 20 || req.Page < 0 || req.Page >= req.Total {
		req.Page, req.Total = 0, 1
	}
	if runes := []rune(req.Title); len(runes) > 40 {
		req.Title = string(runes[:40])
	}

	c.hub.BroadcastToRoom(room.ID, "GAME_INTRO", map[string]any{
		"roomId": room.ID,
		"active": req.Active,
		"page":   req.Page,
		"total":  req.Total,
		"title":  req.Title,
	})
}

// ─── 玩家投稿 ────────────────────────────────────────────

func (c *Client) handleSubmitPhoto(data any) {
	if c.RoomID == "" || c.IsHost {
		c.sendError("NOT_PLAYER", "只有玩家可以上傳照片")
		return
	}

	var req struct {
		PhotoID string `json:"photoId"`
	}
	if err := decode(data, &req); err != nil || req.PhotoID == "" {
		c.sendError("BAD_PAYLOAD", "上傳參數格式錯誤")
		return
	}

	room, err := c.hub.roomService.GetRoom(c.RoomID)
	if err != nil {
		c.sendError("ROOM_NOT_FOUND", "房間已經不存在了")
		return
	}

	player, ok := room.GetPlayer(c.PlayerID)
	if !ok {
		c.sendError("PLAYER_NOT_FOUND", "你已經不在這個房間裡了")
		return
	}

	// 確認這張照片真的是上傳到這個房間的，避免被塞別房的 photoId
	photo, err := c.hub.photoStore.Get(req.PhotoID)
	if err != nil || photo.RoomID != room.ID {
		c.sendError("PHOTO_NOT_FOUND", "找不到這張照片，請重新拍一次")
		return
	}

	url := "/api/photos/" + photo.ID
	sub, replacedPhotoID, err := c.hub.gameService.AddSubmission(room, player, photo.ID, url)
	if err != nil {
		switch err {
		case services.ErrNotShooting:
			c.sendError("NOT_SHOOTING", "現在不是拍照時間")
		case services.ErrCandidatesFull:
			c.sendError("NOT_SHOOTING", err.Error())
		default:
			c.sendError("SUBMIT_FAILED", err.Error())
		}
		c.hub.photoStore.Delete(photo.ID)
		return
	}

	replaced := replacedPhotoID != ""
	if replaced {
		c.hub.photoStore.Delete(replacedPhotoID)
	}

	c.sendMessage("PHOTO_ACCEPTED", map[string]any{
		"photoId":  sub.PhotoID,
		"url":      sub.URL,
		"order":    sub.Order,
		"replaced": replaced,
	})

	c.hub.BroadcastToRoom(room.ID, "PHOTO_SUBMITTED", map[string]any{
		"roomId":        room.ID,
		"questionIndex": room.CurrentQuestion,
		"photo":         sub,
		"replaced":      replaced,
		"submitted":     len(room.RoundPhotos),
		"totalPlayers":  room.ConnectedPlayerCount(),
	})

	// 投票模式湊滿候選張數就停止收照片、開始投票倒數
	if c.hub.gameService.CandidatesFull(room) {
		c.hub.closeRound(room, "候選照片湊滿了，開始投票！")
		return
	}

	// 單人模式全員交卷就提前收桌，不用等倒數走完
	if c.hub.gameService.AllPlayersSubmitted(room) {
		c.hub.closeRound(room, "全員都拍完了！")
	}
}
