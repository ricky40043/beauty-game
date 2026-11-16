package handlers_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"beauty-game/internal/examples"
	"beauty-game/internal/handlers"
	"beauty-game/internal/models"
	"beauty-game/internal/services"

	"github.com/gin-gonic/gin"
)

const testAdminToken = "secret"

type packServer struct {
	http      *httptest.Server
	questions *services.QuestionStore
	images    *examples.Store
}

func newPackServer(t *testing.T) *packServer {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dir := t.TempDir()
	images, err := examples.NewStore(dir)
	if err != nil {
		t.Fatalf("建立示範圖庫失敗: %v", err)
	}
	questions, err := services.NewQuestionStore(dir)
	if err != nil {
		t.Fatalf("建立題目儲存失敗: %v", err)
	}

	example := handlers.NewExampleHandler(images, services.NewQuestionService(questions), testAdminToken)

	router := gin.New()
	router.GET("/api/questions/:questionId/example", example.Get)
	admin := router.Group("/api/admin", example.RequireAdmin)
	admin.GET("/pack", example.ExportPack)
	admin.POST("/pack", example.ImportPack)

	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return &packServer{http: srv, questions: questions, images: images}
}

func jpegBytes(fill byte, size int) []byte {
	data := bytes.Repeat([]byte{fill}, size)
	copy(data, []byte{0xFF, 0xD8, 0xFF, 0xE0})
	return data
}

// buildZip 依序把檔案寫成 zip
func buildZip(t *testing.T, files [][2]any) []byte {
	t.Helper()
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	for _, f := range files {
		w, err := zw.Create(f[0].(string))
		if err != nil {
			t.Fatalf("建立 zip 項目失敗: %v", err)
		}
		if _, err := w.Write(f[1].([]byte)); err != nil {
			t.Fatalf("寫入 zip 失敗: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("關閉 zip 失敗: %v", err)
	}
	return buf.Bytes()
}

func (s *packServer) importPack(t *testing.T, pack []byte, token string) (int, handlers.PackImportResult) {
	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("pack", "pack.zip")
	_, _ = part.Write(pack)
	_ = writer.Close()

	req, _ := http.NewRequest(http.MethodPost, s.http.URL+"/api/admin/pack", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if token != "" {
		req.Header.Set("X-Admin-Token", token)
	}

	resp, err := s.http.Client().Do(req)
	if err != nil {
		t.Fatalf("匯入請求失敗: %v", err)
	}
	defer resp.Body.Close()

	var out handlers.PackImportResult
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

const packJSON = `{
  "version": 1,
  "name": "測試題目包",
  "mode": "imitate",
  "questions": [
    {"text": "模仿魯夫的招牌大笑", "category": "im_anime", "credit": "© 尾田栄一郎／集英社", "image": "images/luffy.jpg"},
    {"text": "模仿孟克的吶喊", "category": "im_surprise", "credit": "Edvard Munch", "image": "images/scream.jpg"},
    {"text": "模仿不存在的圖", "category": "im_star", "image": "images/missing.jpg"},
    {"text": "想偷看別的檔案", "category": "im_star", "image": "../../etc/passwd"},
    {"text": "   "},
    {"text": "全員一起比 YA", "mode": "group"}
  ]
}`

// TestPackImportExportRoundTrip 題目包匯入 → 圖片讀得到 → 匯出 → 匯入另一台，內容要一樣
func TestPackImportExportRoundTrip(t *testing.T) {
	srv := newPackServer(t)

	luffy, scream := jpegBytes(0x11, 4096), jpegBytes(0x22, 8192)

	// 模擬在 Finder 對資料夾按「壓縮」：多一層資料夾，還夾帶 __MACOSX
	pack := buildZip(t, [][2]any{
		{"__MACOSX/題目包/._pack.json", []byte("junk")},
		{"題目包/pack.json", append([]byte{0xEF, 0xBB, 0xBF}, []byte(packJSON)...)},
		{"題目包/images/luffy.jpg", luffy},
		{"題目包/images/scream.jpg", scream},
	})

	if status, _ := srv.importPack(t, pack, ""); status != http.StatusUnauthorized {
		t.Fatalf("沒帶後台密碼應該被擋，實際回應碼 %d", status)
	}

	status, result := srv.importPack(t, pack, testAdminToken)
	if status != http.StatusOK {
		t.Fatalf("匯入回應碼 %d，預期 200", status)
	}
	if result.Added != 5 || result.Updated != 0 || result.Images != 2 || result.Skipped != 1 {
		t.Fatalf("匯入結果不對：%+v", result)
	}
	if len(result.Warnings) != 2 {
		t.Fatalf("缺圖的兩題要各有一則提醒，實際 %v", result.Warnings)
	}

	imitate := srv.questions.Custom(models.ModeImitate)
	if len(imitate) != 4 {
		t.Fatalf("應該匯入 4 題模仿題，實際 %d", len(imitate))
	}
	if imitate[0].Category != models.CategoryImAnime || imitate[0].Credit != "© 尾田栄一郎／集英社" {
		t.Fatalf("分類或出處沒有帶進來：%+v", imitate[0])
	}
	if group := srv.questions.Custom(models.ModeGroup); len(group) != 1 {
		t.Fatalf("題目自己寫的 mode 要優先於整包預設，團體題應該有 1 題，實際 %d", len(group))
	}

	resp, err := http.Get(srv.http.URL + "/api/questions/" + strconv.Itoa(imitate[0].ID) + "/example")
	if err != nil {
		t.Fatalf("讀示範圖失敗: %v", err)
	}
	served, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Equal(served, luffy) {
		t.Fatal("匯入的圖片跟讀回來的不一樣")
	}

	// 同一包再匯一次：不會多出題目，圖片蓋回原本的編號
	status, again := srv.importPack(t, pack, testAdminToken)
	if status != http.StatusOK || again.Added != 0 || again.Updated != 5 || again.Images != 2 {
		t.Fatalf("重複匯入的結果不對（%d）：%+v", status, again)
	}
	if got := srv.questions.Custom(models.ModeImitate); len(got) != 4 || got[0].ID != imitate[0].ID {
		t.Fatalf("重複匯入不該新增題目或換編號，實際 %d 題", len(got))
	}

	// 匯出（用網址上的 token，因為瀏覽器下載連結帶不了標頭）
	resp, err = http.Get(srv.http.URL + "/api/admin/pack?mode=imitate&token=" + testAdminToken)
	if err != nil {
		t.Fatalf("匯出失敗: %v", err)
	}
	exported, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("匯出回應不對：%d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	zr, err := zip.NewReader(bytes.NewReader(exported), int64(len(exported)))
	if err != nil {
		t.Fatalf("匯出的不是有效 zip: %v", err)
	}
	if len(zr.File) != 3 {
		t.Fatalf("匯出應該有 pack.json + 2 張圖，實際 %d 個檔案", len(zr.File))
	}

	// 匯出的檔案要能原封不動匯進另一台
	other := newPackServer(t)
	status, moved := other.importPack(t, exported, testAdminToken)
	if status != http.StatusOK || moved.Added != 4 || moved.Images != 2 {
		t.Fatalf("匯出的題目包匯不進另一台（%d）：%+v", status, moved)
	}
	copied := other.questions.Custom(models.ModeImitate)
	if copied[1].Text != "模仿孟克的吶喊" || copied[1].Credit != "Edvard Munch" || copied[1].Category != models.CategoryImSurprise {
		t.Fatalf("搬過去的題目內容不對：%+v", copied[1])
	}
	if data, _, ok := other.images.Get(copied[1].ID); !ok || !bytes.Equal(data, scream) {
		t.Fatal("搬過去的圖片不對")
	}
}

// TestPackImportRejectsBadInput 壞掉的題目包要整包擋下，不能留下半套資料
func TestPackImportRejectsBadInput(t *testing.T) {
	srv := newPackServer(t)

	cases := map[string][]byte{
		"不是 zip":       []byte("this is not a zip"),
		"沒有 pack.json": buildZip(t, [][2]any{{"images/a.jpg", jpegBytes(1, 64)}}),
		"pack.json 壞掉": buildZip(t, [][2]any{{"pack.json", []byte("{not json")}}),
		"沒有題目":         buildZip(t, [][2]any{{"pack.json", []byte(`{"version":1,"questions":[]}`)}}),
		"版本太新":         buildZip(t, [][2]any{{"pack.json", []byte(`{"version":99,"questions":[{"text":"x"}]}`)}}),
	}
	for name, pack := range cases {
		if status, _ := srv.importPack(t, pack, testAdminToken); status != http.StatusBadRequest {
			t.Errorf("%s：應該回 400，實際 %d", name, status)
		}
	}
	if srv.questions.Count() != 0 {
		t.Fatalf("被擋下的題目包不該留下題目，實際 %d 題", srv.questions.Count())
	}

	// 不是圖片的檔案、超過上限的圖片：題目照樣匯入，但圖不存並提醒
	huge := jpegBytes(0x33, examples.MaxOverrideBytes+1)
	pack := buildZip(t, [][2]any{
		{"pack.json", []byte(`{"version":1,"mode":"imitate","questions":[
			{"text":"圖太大","image":"big.jpg"},{"text":"不是圖","image":"note.txt"}]}`)},
		{"big.jpg", huge},
		{"note.txt", []byte("hello")},
	})
	status, result := srv.importPack(t, pack, testAdminToken)
	if status != http.StatusOK || result.Added != 2 || result.Images != 0 || len(result.Warnings) != 2 {
		t.Fatalf("壞圖片應該只提醒不擋題目（%d）：%+v", status, result)
	}
}
