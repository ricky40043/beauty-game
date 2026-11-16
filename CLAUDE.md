# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

「今日我最美」— a photo-based party game. The host opens a big screen (TV/laptop), players join by scanning a QR code on their phones. Each round shows a mission ("拍出你最兇的臉"), players shoot and upload a photo, submissions pop onto the host screen in real time, and the host picks 1–5 winners before advancing. Go WebSocket backend + Vue 3 frontend, all in Traditional Chinese (zh-TW).

Everything runs in memory — no database, no Redis, no disk. Photos live in a per-room in-memory store and are purged when the room is reset, closed, or idle-cleaned.

## Development Commands

```bash
./start.sh                       # 後端 :8081 + 前端 :3344，一起起

cd backend && go run cmd/main.go # 只跑後端
cd backend && go test ./...      # 整合測試（約 15 秒，含一題 15 秒倒數的真實等待）
cd backend && gofmt -w ./cmd ./internal

cd frontend && npm run dev       # Vite dev server，proxy /api 與 /ws 到 :8081
cd frontend && npm run build     # vue-tsc 型別檢查 + production build
cd frontend && npm run type-check
```

`backend/static/` 是前端 build 的產物複本（已被 gitignore）。存在時後端單獨跑就能在 `:8081` 提供完整 app；改了前端要重新 `npm run build && cp -r frontend/dist backend/static` 才會更新。

## Architecture

### Backend (`backend/`)

**Hub-and-Spoke WebSocket：**
- `internal/websocket/hub.go` — Hub 管理連線、房間廣播群組、閒置房間清理（2 小時）
- `internal/websocket/client.go` — 每條連線一個 Client（`readPump`/`writePump`），房間類訊息處理
- `internal/websocket/round.go` — 回合流程：出題、每秒倒數、收桌、評選、下一題、結算

**服務層：**
- `internal/services/game_service.go` — 回合狀態機與計分。**所有會改動 Room 的動作都必須經過這裡的 mutex**，Hub 與 Client 不直接改 Room 欄位
- `internal/services/room_service.go` — 記憶體房間 CRUD、玩家進出、自動暱稱、房號產生（去掉 0/O/1/I）
- `internal/services/question_service.go` / `question_bank.go` — 內建 94 題題庫（solo 72 / group 22）、隨機抽題（可勾分類，勾了就各分類平均輪流抽）、自選題序組題
- `internal/services/question_store.go` — 後台自訂題目與停用清單，落地成 `{EXAMPLE_DIR}/questions.json`（先寫暫存檔再 rename）
- `internal/storage/photo_store.go` — 記憶體照片庫，magic bytes 驗格式，per-room 張數與容量配額
- `internal/examples/` — 題目示範圖。`figure.go` 是火柴人 SVG 產生器（肢體用 polyline 畫出關節，頭與臉最後畫才不會被手臂穿過），`scenes.go` 是 22 題團體題的站位設定，`store.go` 是房主自訂圖的磁碟覆寫層
- `internal/handlers/example_handler.go` — 示範圖讀取（自訂圖優先、退回內建、都沒有 404）與後台上傳/刪除
- `internal/handlers/pack_handler.go` — 題目包（zip：`pack.json` + 圖片）的匯出與匯入，見「模仿模式與題目包」
- `internal/names/names.go` — 免取名模式的「形容詞 + 動物 + emoji」暱稱產生器

**入口：** `cmd/main.go` — config → photoStore → services → Hub → Gin routes → graceful shutdown

### Frontend (`frontend/src/`)

**Stores（Pinia）：**
- `stores/socket.ts` — WebSocket 連線、指數退避重連、localStorage session（`beauty_game_session`）恢復、訊息路由與跳頁
- `stores/game.ts` — 房間、我是誰、當前題目、本回合照片、分數、歷史
- `stores/ui.ts` — toast

**一次性事件走 `utils/bus.ts`**（照片彈出、得獎公布），不塞進 store 狀態。

**Views：** Home / CreateRoom / JoinRoom / Lobby / GameHost / GamePlayer / Results / NotFound
主畫面（房主）與手機端（玩家）共用 `LobbyView`，用 `isHost` 分岔成兩套版面。

**關鍵元件：**
- `CameraCapture.vue` — 主路徑 `getUserMedia` 全螢幕預覽 + 前後鏡頭切換；不可用時自動退回 `<input type="file" capture>`。按快門就直接上傳（沒有確認步驟），失敗才出現「再傳一次」，重拍會覆蓋
- `PhotoPopupLayer.vue` — 照片彈出停 **3 秒**淡出，隨機 **±30 度**傾斜疊成相片堆。傾斜角走 CSS 變數 `--tilt`，否則進場動畫的 `scale()` 會把旋轉整個覆蓋掉
- `PhotoStrip.vue` — 主畫面常駐「最快前 N 張」縮圖。點照片只放大（倒數照跑、大家照樣上傳）；一般模式每張底下有「投給它」，房主可邊拍邊排名次（記在照片主人身上），按「公布結果」才收桌套用；倒數結束進評選時名次會帶進 `JudgePanel`
- `JudgePanel.vue` — 房主評選，操作跟拍照中的縮圖列一致：點照片看大圖，照片下方（或放大圖下方）「投給它」依序給名次、再按取消，徽章以大數字顯示名次
- `QuestionPicker.vue` — 建房與大廳共用的題目選擇器（分類、搜尋、排序、自訂題）
- `ChampionReveal.vue` — 結算時只在主畫面播的冠軍動畫：每題第一名照片快閃（越來越快）→ 停頓 → 冠軍登場，最後讓房主選下載（`WinnersDownload.vue`：每題第 1 名 zip 或 canvas 拼貼圖）或取消。號角與掌聲由 `useCheer.ts` 用 Web Audio 合成，不打包音檔

## 題庫來源

實際出題的題庫 = **內建題（編譯進程式）+ 後台自訂題（存磁碟）− 被停用的**，由
`QuestionService.GetBank()` 合併。專案**沒有資料庫**，自訂題目就是一個 JSON 檔。

編號分段刻意錯開，看編號就知道來源：

| 範圍 | 用途 |
|---|---|
| 1001~1910 | 內建單人題（百位數 = 分類：10 表情、11 模仿、12 自拍姿勢、13 找顏色、14 找物品、16 學生、17 職場、18 教會、19 聖誕市集；改題目一律給新編號，不重用舊編號） |
| 2001~2025 | 內建團體題 |
| 9000+ | 房主建房時臨時打的題目（不落地，只存在該房間） |
| 9999 | 試玩題 |
| 30000+ | 後台新增的自訂題（落地）。**模仿模式的題目全部在這一段**，沒有內建題 |

`questions.json` 存了 `nextId` 並且只增不減。**不能改用「現有最大值 +1」** ——
示範圖是以題號當檔名，編號被回收的話新題目會接到上一題留下來的圖。

房間會記住玩過的題目（`Room.PlayedQuestionIDs`）。隨機出題的房間「再來一局」時由 `MarkPlayedAndRedraw`
換一批沒出過的，大廳手動重抽也會避開；勾選分類裡沒出過的不夠時才允許重複。自選題目的房間維持主持人排的題目。

內建題不能改也不能刪（它們在執行檔裡），但可以停用讓它不再被抽到。
`services.AllQuestions()` 一律只回內建題，後台列表要靠它才看得到被停用的項目
（`GetBank()` 已經濾掉了）。

## 題目示範圖

`GET /api/questions/:id/example` 依序找：房主上傳的自訂圖 → 內建 SVG → 404。
前端不預先問「這題有沒有圖」，直接載入、`@error` 時把區塊收起來，房主之後補圖會自動生效。

只有團體題有內建圖（`internal/examples/scenes.go`），`examples_test.go` 會確保**每一題團體題都有圖**，新增團體題忘記補圖時測試會失敗。

後台在 `/admin`，寫入操作由 `ADMIN_TOKEN` 保護（未設則不驗證）。自訂圖寫到 `EXAMPLE_DIR` 磁碟 —— 這是刻意的：示範圖屬於「內容設定」，重啟後應該還在；玩家拍的照片仍然只在記憶體、不落地。

**不從網路抓圖**：版權素材不可打包進會對外部署的 App，內建圖一律程式自己畫。
模仿模式要用的角色圖、明星照因此**不進 Git**（這個 repo 是公開的），一律由房主在後台用題目包匯入。

## 模仿模式與題目包

第三種模式 `imitate`（`models.ModeImitate`）：每一題配一張圖，大家模仿圖裡的表情。
計分與「全員交完自動收桌」跟單人模式一樣 —— 判斷一律用 `GameMode.IsIndividual()`，不要寫 `== ModeSolo`。

- **沒有內建題**。題目全部是後台自訂題（30000+），圖就是該題的示範圖（`{EXAMPLE_DIR}/{id}.jpg`）。
  題庫是空的時建房頁會擋下來並指到後台；新部署的環境要先匯入題目包才能開模仿房
- 分類四個：`im_classic` 經典表情篇、`im_anime` 動漫篇、`im_star` 明星篇、`im_surprise` 驚訝表情篇
- `Question.Credit`（選填，上限 120 字）是圖片出處，主畫面與後台會以小字顯示在圖片下方
- 主畫面拍照中把圖放大顯示，評選時縮在題目旁邊、點一下全螢幕對照；手機端是相機上方的縮圖、點一下放大

**題目包**是一個 zip：根目錄（或唯一的一層資料夾裡）一份 `pack.json`，旁邊放圖片。

```json
{ "version": 1, "name": "…", "mode": "imitate",
  "questions": [{ "text": "魯夫：咧嘴大笑", "category": "im_anime", "credit": "…", "image": "images/luffy.jpg" }] }
```

- `GET /api/admin/pack?mode=imitate` 匯出（不給 mode 就是全部自訂題；沒有題目回 404），格式與匯入相同，可拿來備份或搬家
- `POST /api/admin/pack`（multipart 欄位 `pack`）匯入。以「模式 + 題目文字」比對：題庫沒有的新增，
  已經有的只更新分類／出處並換圖，所以同一包重複匯入不會長出重複題
- 上限：zip 64MB、500 題、每張圖 4MB（跟單張上傳同一個 `examples.MaxOverrideBytes`）、`pack.json` 2MB。
  缺圖、圖太大、格式不對只會列在回應的 `warnings`，不會擋下整包
- 讀 zip 內的檔案一律走 `readZipEntry` 的 `LimitReader`，不能相信標頭寫的大小

## 試玩回合

建房可勾選「開場先試玩一輪」（`Room.PracticeEnabled`）。開始遊戲後先進 `InPractice` 狀態：
用固定的 `models.PracticeQuestion`、**不倒數**（`TimeLeft = 0`、不啟計時器）、**不計分**、
**不自動收桌**（`AllPlayersSubmitted` 在試玩時一律回 false），主畫面顯示全部投稿而非前 5 張。
房主按 `END_PRACTICE` 才清掉試玩照片並進正式第 1 題。
試玩題目可以選（`Room.PracticeText`，建房與大廳兩個設定彈窗都能改，元件是 `OpeningSettings.vue`）。
空字串代表用該模式的預設題：單人「比出小愛心」、團體「全員一起比 YA」。
現成選項寫在前端 `types/index.ts` 的 `PRACTICE_PRESETS`，第一個必須跟後端 `models.DefaultPracticeText` 一致；
題目內容一律由 `Room.PracticeQuestionData()` 產生，不要直接讀 `models.PracticeQuestion.Text`。

## 玩法說明（`Room.IntroEnabled`）

建房預設勾「開始前先播玩法說明」。房主按「開始遊戲」時主畫面先疊上 `GameIntro.vue`：
依房間設定產生的投影片（題數、每題秒數、得獎名額；投票模式改講「搶最快的前 N 張」與投票秒數；有試玩才有試玩頁），
頁首進度條的 CSS 動畫跑完就自動翻頁（`@animationend`），最後一頁停著等房主按開始。

- **這是純前端流程**：播放期間房間狀態仍是 `waiting`，按「開始」或「跳過說明」才送 `START_GAME`，所以播的時候還能掃碼加入
- 伺服器只做兩件事：存設定、把房主送的 `GAME_INTRO`（頁次與標題）轉播給玩家，手機顯示「請看大螢幕」。
  房間不在大廳時這則訊息會被丟掉；手機那層在 `GAME_STARTED`、`NEW_QUESTION`、回大廳、房主斷線時都會收掉
- 「再來一局」（`ResetToLobby`）會把 `IntroEnabled` 關掉，同一批人不用再看一次；要重播在大廳的設定彈窗重新打開
- 投影片上的分數（100/80/60/40/20、+15/+10/+5、團體 +50）是寫在 `GameIntro.vue` 裡的，改計分規則時要一起改

## 計分規則（`services/game_service.go`）

- 每人每題只有一張投稿，再傳就是覆蓋（沿用抵達順序、不重複給分）
- 完成上傳 +10
- 抵達順序前三 +15 / +10 / +5
- 得獎依房主點選順序 100 / 80 / 60 / 40 / 20，第 6 名起 10 分（`PointsForRank`）
- 公布得獎後停 `Room.ResultSeconds` 秒（預設 2，0 = 手動）由伺服器自動換題（`scheduleAutoAdvance`），主畫面底部有倒數條。
  計時器與房主按「下一題」可能同時發生，兩邊都要先 `ClaimAdvance` 搶換題權，否則會連跳兩題
- 沒有得獎者（沒人投稿或房主選「這題都不選」）時伺服器送 empty 的 ROUND_RESULT 後直接換題（`skipAndAdvance`），前端不切到結果畫面
- 每題得獎名額 `Room.MaxWinners` 建房與大廳都可設，預設 5，0 = 全部投稿都能排名
- 排行榜同分同名次（1、1、3），同分第一名全部算冠軍
- 團體模式該回合有得獎時，全場每人再 +50 合作分

## 投票模式（`Room.VoteMode`）

建房或大廳打開後，正式題不由房主評選，改由玩家投票：
- 最快交的前 `VoteCandidates` 張（預設 5，2~20）是候選；湊滿就收桌（`CandidatesFull` → `closeRound`），之後再上傳回 `ErrCandidatesFull`
- 拍照中就能投（`CAST_VOTE`），湊滿或拍照時間到後進 `voting` 狀態，倒數 `VoteSeconds` 秒（預設 10，5~25），由 `runVoteTimer` 驅動
- 每人一票、可改投、不能投自己。票記成「投票者 → 照片主人 playerId」，重拍換照片票不會掉
- 倒數結束 `ApplyVotes`：依票數排名，同票時先上傳的名次較前、拿較多分（不共用名次），0 票不算，套用得獎名額與 100/80/60… 分；沒人投票就當空結果直接下一題
- 試玩回合不投票。投票模式下主持人點照片只是看大圖；要提早開始投票按「開始投票 →」（`END_SHOOTING`），不必湊滿
- 投票設定要出現在 `JOIN_SUCCESS`、`GAME_STARTED`，否則玩家手機不會出現「拍照／投票」分頁
- 手機投票：點照片全螢幕放大，下方「投票給這個人」；小卡片下的「投這張」也可以
- 主畫面拍照中、投票中、評選中都能「跳過這一題」（`SKIP_ROUND`）；試玩不行，要用「結束試玩」

## 部署後的舊分頁

單頁 App 部署後不會自己更新，開著的分頁會繼續跑舊程式（實際發生過：舊分頁沒有投票功能，看起來像「投票壞了」）。
`socket.ts` 在 WebSocket 重連時比對 `/` 指向的主程式檔名，不同就整頁重新載入；同一個新版本只重載一次，避免 CDN 快取造成無限重整。

## WebSocket 協定

**Client → Server：** `CREATE_ROOM`、`JOIN_ROOM`、`REJOIN_ROOM`、`CHECK_ROOM`、`RENAME_PLAYER`、`UPDATE_SETTINGS`、`START_GAME`、`SUBMIT_PHOTO`、`END_SHOOTING`、`PICK_WINNERS`、`CAST_VOTE`、`SKIP_ROUND`、`NEXT_QUESTION`、`GAME_INTRO`、`RESET_ROOM_TO_LOBBY`、`LEAVE_ROOM`、`PING`

**Server → Client：** `ROOM_CREATED`、`JOIN_SUCCESS`、`PLAYER_JOINED/LEFT/DISCONNECTED/REJOINED/RENAMED`、`ROOM_STATUS`、`REJOIN_SUCCESS`、`SETTINGS_UPDATED`、`GAME_INTRO`、`GAME_STARTED`、`NEW_QUESTION`、`TIMER_UPDATE`、`PHOTO_SUBMITTED`、`PHOTO_ACCEPTED`、`ROUND_CLOSED`、`VOTING_STARTED`、`VOTES_UPDATED`、`VOTE_ACCEPTED`、`ROUND_RESULT`、`GAME_FINISHED`、`ROOM_RESET_TO_LOBBY`、`ROOM_CLOSED`、`HOST_DISCONNECTED/RECONNECTED`、`ERROR`、`PONG`

**REST 端點：** `/api/health`、`/api/rooms/:roomId/winners.zip`（每題第 1 名打包）、`/api/questions`、`/api/questions/:id/example`、`/api/rooms/:roomId`、`/api/rooms/:roomId/photos`、`/api/photos/:photoId`、`/api/admin/examples`、`/api/admin/questions/:id/example`、`/api/admin/pack`（題目包匯出／匯入）

**照片不走 WebSocket。** 前端壓縮後 `POST /api/rooms/:roomId/photos`（multipart，欄位 `photo`）拿到 `photoId`，再用 `SUBMIT_PHOTO` 送 id；`maxMessageSize` 因此只有 8KB。

## 記憶體與磁碟的成長界線

會寫進磁碟的只有 `{EXAMPLE_DIR}` 底下的自訂題目（`questions.json`）與自訂示範圖，
兩者都被題數綁住：題目每筆約 150 bytes、示範圖每題最多一張且上限 4MB。不會無限成長。
模仿模式每題都有圖，所以磁碟用量會明顯比以前大（99 題約 15MB）。

玩家照片只在記憶體，每間房有 `MAX_ROOM_PHOTOS` 與 `MAX_ROOM_BYTES` 上限
（程式預設 300 張 / 80MB，地端 compose 放大到 400 張 / 512MB）。
**換題時必須呼叫 `releaseRoundPhotos`**：它只清 `room.RoundPhotos` 這個列表是不夠的，
照片實體留在照片庫裡會累積整場，20 人玩到第 15 題左右就把配額吃光，玩家上傳開始收到
507「這個房間的照片已達上限」。得獎照片要保留 —— 結算頁的照片牆靠它們。

抓配額時**張數比容量更容易先撞到**：一間房的用量是「累積的得獎照片 + 當前這題的照片」，
50 題 × 每題 5 名 = 250 張得獎，加上當前題 30 人就是 280 張，兩個上限要一起調。

配額是在 **request body 整包讀進記憶體之後**才檢查的（`ParseMultipartForm` 一份、
`io.ReadAll` 再一份），所以被 507 擋掉的上傳一樣付了完整的頻寬與記憶體。
實測 16 條併發 8MB 上傳、只存下 80MB，RSS 就衝到 1.1GB —— 部署時要留這個瞬間放大的餘裕，
`docker-compose.yml` 的 `mem_limit` 是為此設的。

## 重要限制

- 手機端用 `h-[100dvh]` + `overflow-hidden` 鎖成一頁。`min-h-screen` 會讓內容超出視窗、底下留一塊黑的，而且網址列伸縮時高度不會跟著變
- **`getUserMedia` 需要 HTTPS 或 localhost。** 手機用區網 IP 走 http 連 dev server 時網頁相機會被擋，`CameraCapture` 會自動退回系統相機，功能不受影響
- 房主不是玩家：房主只負責主畫面與評選，不參與拍照與計分
- 房主身分靠 `hostToken`（localStorage）驗證，換連線重連後仍是房主
- 身分同時存在 sessionStorage（每個分頁各自一份）與 localStorage（新分頁、重掃 QR 用），讀的時候先看分頁自己的。
  同一台電腦開房主分頁＋玩家分頁時才不會互相蓋掉。打開大廳／遊戲／結算網址卻沒有這間房的身分，會被帶到加入頁
- 玩家身分靠 `playerId`：斷線、重新整理、關分頁重掃 QR 都會接回同一人（名字、分數、本題投稿都在）。
  `joinRoom()` 發現手上已有同一間房的 session 時會先走 `CHECK_ROOM → REJOIN_ROOM`，伺服器說人不在了才真的 `JOIN_ROOM` ——
  否則玩家按上一頁回加入頁再按「加入」會變成新玩家、留下幽靈。換瀏覽器（例如 LINE 內建瀏覽器 vs Safari）storage 不共用，會是新玩家

## Coding Conventions

- **Vue：** `<script setup lang="ts">` + Composition API
- **Go：** gofmt、錯誤一律處理、註解寫「為什麼」而非「做什麼」
- **CSS：** Tailwind utilities；共用樣式放 `style.css` 的 `@layer components`（`.btn` / `.card` / `.field`）
- **命名：** Vue 元件 PascalCase、TS 檔 camelCase、Go 檔 snake_case
- 所有面向使用者的文字都是繁體中文

## Deployment

單一 Docker image（前端 build → 後端 build + **測試當關卡** → alpine），`render.yaml` 可直接 Render Blueprint 部署。`FRONTEND_URL` 決定 QR code 指向哪裡。
