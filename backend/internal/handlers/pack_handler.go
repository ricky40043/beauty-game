package handlers

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"beauty-game/internal/examples"
	"beauty-game/internal/models"
	"beauty-game/internal/services"

	"github.com/gin-gonic/gin"
)

// ─── 題目包 ──────────────────────────────────────────────
//
// 題目包是一個 zip：根目錄一份 pack.json 列出題目，旁邊放它們的圖片。
// 模仿模式的題目每一題都要配一張圖，而角色圖、明星照不適合放進（公開的）Git，
// 所以整批內容走這條路：在自己電腦上準備好 zip，到後台匯入，直接寫進伺服器的資料夾。
// 匯出則是同一個格式，可以拿來備份或搬到另一台。

const (
	packVersion = 1
	// MaxPackBytes 題目包 zip 的大小上限
	MaxPackBytes = 64 << 20
	// MaxPackQuestions 一包最多幾題
	MaxPackQuestions = 500
	packManifestName = "pack.json"
)

type packQuestion struct {
	Text       string          `json:"text"`
	Mode       models.GameMode `json:"mode,omitempty"`
	Category   string          `json:"category,omitempty"`
	Difficulty int             `json:"difficulty,omitempty"`
	Credit     string          `json:"credit,omitempty"`
	// Image 圖片在 zip 裡的相對路徑（相對於 pack.json），沒有圖就留空
	Image string `json:"image,omitempty"`
}

type packManifest struct {
	Version int    `json:"version"`
	Name    string `json:"name,omitempty"`
	// Mode 整包的預設模式，個別題目沒寫 mode 時用這個
	Mode       models.GameMode `json:"mode,omitempty"`
	ExportedAt string          `json:"exportedAt,omitempty"`
	Questions  []packQuestion  `json:"questions"`
}

var packExtByType = map[string]string{
	"image/jpeg":    "jpg",
	"image/png":     "png",
	"image/webp":    "webp",
	"image/svg+xml": "svg",
}

// ExportPack GET /api/admin/pack?mode=imitate
// 把後台新增的題目連同圖片打包下載。mode 不給就是三種模式全部。
// 只包含後台自訂的題目；內建題寫在程式裡，不需要也不能匯入。
func (h *ExampleHandler) ExportPack(c *gin.Context) {
	modes := []models.GameMode{models.ModeImitate, models.ModeSolo, models.ModeGroup}
	label := "全部"
	if raw := c.Query("mode"); raw != "" {
		mode := models.ParseMode(raw)
		modes = []models.GameMode{mode}
		label = string(mode)
	}

	type image struct {
		name string
		data []byte
	}
	manifest := packManifest{
		Version:    packVersion,
		Name:       "今日我最美 題目包",
		ExportedAt: time.Now().Format(time.RFC3339),
		Questions:  make([]packQuestion, 0, 64),
	}
	images := make([]image, 0, 64)

	for _, mode := range modes {
		for _, q := range h.questionStore().Custom(mode) {
			entry := packQuestion{
				Text:       q.Text,
				Mode:       q.Mode,
				Category:   q.Category,
				Difficulty: q.Difficulty,
				Credit:     q.Credit,
			}
			if data, contentType, found := h.store.Get(q.ID); found {
				entry.Image = "images/" + strconv.Itoa(q.ID) + "." + packExtByType[contentType]
				images = append(images, image{name: entry.Image, data: data})
			}
			manifest.Questions = append(manifest.Questions, entry)
		}
	}

	if len(manifest.Questions) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "還沒有任何自訂題目可以匯出"})
		return
	}

	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "產生題目包失敗"})
		return
	}

	stamp := time.Now().Format("20060102")
	zipName := fmt.Sprintf("今日我最美-題目包-%s-%s.zip", label, stamp)
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="pack-%s-%s.zip"; filename*=UTF-8''%s`,
		label2ascii(label), stamp, url.PathEscape(zipName)))
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusOK)

	zw := zip.NewWriter(c.Writer)
	now := time.Now()
	w, err := zw.CreateHeader(&zip.FileHeader{Name: packManifestName, Method: zip.Deflate, Modified: now})
	if err != nil {
		return
	}
	if _, err := w.Write(raw); err != nil {
		return
	}
	for _, img := range images {
		// 圖片本來就壓縮過了，直接 Store
		w, err := zw.CreateHeader(&zip.FileHeader{Name: img.name, Method: zip.Store, Modified: now})
		if err != nil {
			return
		}
		if _, err := w.Write(img.data); err != nil {
			return
		}
	}
	_ = zw.Close()
}

// label2ascii Content-Disposition 的 filename= 只能放 ASCII，中文的「全部」換成 all
func label2ascii(label string) string {
	if label == "全部" {
		return "all"
	}
	return label
}

// ImportPack POST /api/admin/pack（multipart，欄位名 pack）
// 匯入題目包：題庫裡沒有的題目會新增，已經有的（同模式、同文字）只更新分類／出處並換上新圖。
func (h *ExampleHandler) ImportPack(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxPackBytes+4096)

	file, err := c.FormFile("pack")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("題目包太大（上限 %d MB）", MaxPackBytes>>20)})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "沒有收到題目包檔案"})
		return
	}

	opened, err := file.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "讀取題目包失敗"})
		return
	}
	defer opened.Close()

	zr, err := zip.NewReader(opened, file.Size)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "這不是有效的 zip 檔"})
		return
	}

	result, err := h.importPack(zr)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errPackSave) {
			status = http.StatusInternalServerError
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

// PackImportResult 匯入結果，後台會原樣顯示給房主看
type PackImportResult struct {
	Added   int `json:"added"`   // 新增了幾題
	Updated int `json:"updated"` // 題庫本來就有、這次更新了幾題
	Images  int `json:"images"`  // 存了幾張圖
	Skipped int `json:"skipped"` // 題目是空的而跳過的筆數
	// Warnings 沒有擋下整包、但房主應該知道的問題（缺圖、圖太大、格式不對）
	Warnings []string `json:"warnings"`
}

var errPackSave = errors.New("寫入題庫失敗")

func (h *ExampleHandler) importPack(zr *zip.Reader) (*PackImportResult, error) {
	manifestFile, base := findPackManifest(zr)
	if manifestFile == nil {
		return nil, errors.New("zip 裡找不到 pack.json")
	}

	raw, err := readZipEntry(manifestFile, 2<<20)
	if err != nil {
		return nil, errors.New("pack.json 讀取失敗或太大")
	}
	// 用記事本存檔常會帶 BOM，Go 的 JSON 解析不吃，先拿掉
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})

	var manifest packManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("pack.json 格式錯誤：%v", err)
	}
	if manifest.Version > packVersion {
		return nil, fmt.Errorf("這個題目包是比較新的格式（version %d），請先更新程式", manifest.Version)
	}
	if len(manifest.Questions) == 0 {
		return nil, errors.New("pack.json 裡沒有任何題目")
	}
	if len(manifest.Questions) > MaxPackQuestions {
		return nil, fmt.Errorf("一包最多 %d 題，這包有 %d 題", MaxPackQuestions, len(manifest.Questions))
	}

	drafts := make([]services.QuestionDraft, len(manifest.Questions))
	for i, q := range manifest.Questions {
		mode := q.Mode
		if mode == "" {
			mode = manifest.Mode
		}
		drafts[i] = services.QuestionDraft{
			Text:       q.Text,
			Mode:       mode,
			Category:   q.Category,
			Difficulty: q.Difficulty,
			Credit:     q.Credit,
		}
	}

	imported, err := h.questionStore().Import(drafts)
	if err != nil {
		return nil, fmt.Errorf("%w：%v", errPackSave, err)
	}

	entries := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		entries[f.Name] = f
	}

	result := &PackImportResult{Warnings: make([]string, 0)}
	for i, item := range imported {
		if item.Question.ID == 0 {
			result.Skipped++
			continue
		}
		if item.Created {
			result.Added++
		} else {
			result.Updated++
		}

		text := item.Question.Text
		imagePath := strings.TrimSpace(manifest.Questions[i].Image)
		if imagePath == "" {
			if item.Question.Mode == models.ModeImitate && !h.store.Has(item.Question.ID) {
				result.Warnings = append(result.Warnings, fmt.Sprintf("「%s」沒有附圖片", text))
			}
			continue
		}

		// path.Join 會把 ../ 收掉；zip 裡的名字本來就不會以 ../ 開頭，所以越界的路徑一定對不到檔案
		entry := entries[path.Join(base, strings.ReplaceAll(imagePath, "\\", "/"))]
		if entry == nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("「%s」的圖片 %s 不在 zip 裡", text, imagePath))
			continue
		}

		data, err := readZipEntry(entry, examples.MaxOverrideBytes)
		if err != nil {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("「%s」的圖片太大（上限 %d MB），沒有存", text, examples.MaxOverrideBytes>>20))
			continue
		}
		if err := h.store.Put(item.Question.ID, data); err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("「%s」的圖片沒有存：%v", text, err))
			continue
		}
		result.Images++
	}

	return result, nil
}

// findPackManifest 找出 pack.json 以及它所在的資料夾。
// 在 Finder 對資料夾按「壓縮」會多包一層資料夾，還會塞進 __MACOSX/，
// 所以不能假設 pack.json 一定在根目錄：取路徑最短的那一份。
func findPackManifest(zr *zip.Reader) (manifest *zip.File, base string) {
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		if path.Base(f.Name) != packManifestName {
			continue
		}
		if manifest == nil || len(f.Name) < len(manifest.Name) {
			manifest = f
		}
	}
	if manifest == nil {
		return nil, ""
	}
	base = path.Dir(manifest.Name)
	if base == "." {
		base = ""
	}
	return manifest, base
}

// readZipEntry 讀出 zip 裡的一個檔案，超過 limit 就視為錯誤。
// 不能相信 zip 標頭寫的大小（壓縮炸彈會謊報），所以用 LimitReader 實際擋。
func readZipEntry(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, examples.ErrTooLarge
	}
	return data, nil
}
