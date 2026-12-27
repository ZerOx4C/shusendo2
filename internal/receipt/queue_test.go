package receipt

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// waitQueue は cond が成り立つまで待つ。
func waitQueue(t *testing.T, q *Queue, cond func([]Job) bool) []Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		list := q.List()
		if cond(list) {
			return list
		}
		if time.Now().After(deadline) {
			t.Fatalf("状態が変わらない: %+v", list)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 幅だけを上限まで縮め、縦横比は保つ。上限以下の画像は拡大しない。
func TestPrepareImageWidth(t *testing.T) {
	for _, c := range []struct{ w, h, wantW, wantH int }{
		{2000, 6000, 1000, 3000},
		{400, 3000, 400, 3000},
	} {
		out, err := prepareImage(testPNG(t, c.w, c.h))
		if err != nil {
			t.Fatal(err)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
		if err != nil || format != "jpeg" || cfg.Width != c.wantW || cfg.Height != c.wantH {
			t.Fatalf("%d×%d: %s %d×%d %v", c.w, c.h, format, cfg.Width, cfg.Height, err)
		}
	}
	if _, err := prepareImage([]byte("x")); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("壊れた画像が ErrInvalidImage にならない: %v", err)
	}
}

// EXIFの向きに従って回す。どの向きでも、直した後の左上が黒くなるように元の画像を作って確かめる。
func TestPrepareImageOrientation(t *testing.T) {
	const w, h = 64, 32
	// 向きごとの、直すと左上に来る元画像の角(右側か、下側か)
	corners := map[int][2]bool{1: {false, false}, 2: {true, false}, 3: {true, true}, 4: {false, true}, 5: {false, false}, 6: {false, true}, 7: {true, true}, 8: {true, false}}
	for o, c := range corners {
		src := image.NewGray(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				if (x >= w/2) != c[0] || (y >= h/2) != c[1] {
					src.SetGray(x, y, color.Gray{Y: 255})
				}
			}
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, src, nil); err != nil {
			t.Fatal(err)
		}
		tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00")
		tiff = append(tiff, byte(o), 0, 0, 0, 0, 0, 0)
		seg := append([]byte("Exif\x00\x00"), tiff...)
		data := []byte{0xFF, 0xD8, 0xFF, 0xE1}
		data = binary.BigEndian.AppendUint16(data, uint16(len(seg)+2))
		data = append(append(data, seg...), buf.Bytes()[2:]...)

		out, err := prepareImage(data)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		wantW, wantH := w, h
		if o >= 5 {
			wantW, wantH = h, w
		}
		b := img.Bounds()
		if b.Dx() != wantW || b.Dy() != wantH {
			t.Fatalf("向き%d: 大きさが違う: %v", o, b)
		}
		dark := func(x, y int) bool { return color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y < 128 }
		if !dark(4, 4) || dark(wantW-5, 4) || dark(4, wantH-5) || dark(wantW-5, wantH-5) {
			t.Fatalf("向き%d: 正しく回っていない", o)
		}
	}
}

// PDFはページごとに1枚になり、ページ順に読み取る。
func TestQueuePDF(t *testing.T) {
	m := &mockOllama{contents: []string{
		"領収証", `{"1: 領収証":"other"}`, `{"chain":"1枚目","branch":"","date":"2026-12-01"}`,
		"領収証", `{"1: 領収証":"other"}`, `{"chain":"2枚目","branch":"","date":"2026-12-02"}`,
	}}
	q := NewQueue(NewReader(m.start(t).URL, "m", noNames))
	defer q.Close()
	added, err := q.Add(context.Background(), testPDF(2), "application/pdf")
	if err != nil || len(added) != 2 {
		t.Fatalf("ページ数分にならない: %+v %v", added, err)
	}
	list := waitQueue(t, q, func(l []Job) bool { return l[1].Status == StatusDone })
	if list[0].Receipt.Payee != "1枚目" || list[1].Receipt.Payee != "2枚目" {
		t.Fatalf("順番が違う: %+v", list)
	}
	// 200ptの正方形を200DPIで描くと約556px
	sent, _ := base64.StdEncoding.DecodeString(m.reqs[0].Messages[0].Images[0])
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(sent))
	if err != nil || cfg.Width < 500 || cfg.Width > 600 {
		t.Fatalf("送った画像が違う: %+v %v", cfg, err)
	}
	if _, err := q.Add(context.Background(), []byte("%PDF-1.4\nbroken"), "application/pdf"); !errors.Is(err, ErrInvalidPDF) {
		t.Fatalf("壊れたPDFが ErrInvalidPDF にならない: %v", err)
	}
}

// 1枚ずつ読み取る。読み取り中のものを消すと中断して次へ進む。
func TestQueueSerialAndDelete(t *testing.T) {
	calls := make(chan struct{}, 10)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		calls <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`{"message":{"content":"{\"payee\":\"店\"}"}}`))
	}))
	defer srv.Close()
	q := NewQueue(NewReader(srv.URL, "m", noNames))
	defer q.Close()
	img := testPNG(t, 10, 10)
	for range 2 {
		if _, err := q.Add(context.Background(), img, "image/png"); err != nil {
			t.Fatal(err)
		}
	}
	<-calls
	list := q.List()
	if list[0].Status != StatusReading || list[1].Status != StatusWaiting {
		t.Fatalf("1枚ずつになっていない: %+v", list)
	}
	if err := q.Delete(list[0].ID); err != nil {
		t.Fatal(err)
	}
	<-calls // 中断して2枚目に進む
	close(release)
	left := waitQueue(t, q, func(l []Job) bool { return len(l) == 1 && l[0].Status == StatusDone })
	if left[0].ID != list[1].ID {
		t.Fatalf("残ったものが違う: %+v", left)
	}
}

// 画像の合計が上限を超えると取り込まず、消すと空く。
func TestQueueFull(t *testing.T) {
	m := &mockOllama{contents: []string{`{}`}}
	q := NewQueue(NewReader(m.start(t).URL, "m", noNames))
	defer q.Close()
	img := testPNG(t, 10, 10)
	jobs, err := q.Add(context.Background(), img, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	q.mu.Lock()
	q.maxBytes = q.bytes
	q.mu.Unlock()
	if _, err := q.Add(context.Background(), img, "image/png"); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("上限を超えても ErrQueueFull にならない: %v", err)
	}
	if err := q.Delete(jobs[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Add(context.Background(), img, "image/png"); err != nil {
		t.Fatalf("消しても取り込めない: %v", err)
	}
}
