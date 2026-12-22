package receipt

import (
	"context"
	"fmt"
	"sync"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
)

// renderDPI はPDFのページを画像にするときの解像度。レシートの小さな文字が読める程度にする。
const renderDPI = 200

var (
	poolOnce sync.Once
	pool     pdfium.Pool
	poolErr  error
)

// getPool はPDFiumのWebAssembly版のプールを初回だけ作って返す(作るのに時間がかかるため)。
func getPool() (pdfium.Pool, error) {
	poolOnce.Do(func() {
		pool, poolErr = webassembly.Init(webassembly.Config{
			MinIdle:  1,
			MaxIdle:  1,
			MaxTotal: 1,
			// PDFはメモリから渡すので、ホストのファイルシステムは見せない
			FSConfig: wazero.NewFSConfig(),
		})
	})
	return pool, poolErr
}

// renderPDF はPDFの各ページを encodeImage でJPEGにし、ページ順に返す。
func renderPDF(ctx context.Context, data []byte) ([][]byte, error) {
	p, err := getPool()
	if err != nil {
		return nil, fmt.Errorf("PDFiumを初期化できない: %w", err)
	}
	inst, err := p.GetInstanceWithContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("PDFiumのインスタンスを得られない: %w", err)
	}
	defer inst.Close()

	doc, err := inst.OpenDocument(&requests.OpenDocument{File: &data})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPDF, err)
	}
	defer inst.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc.Document})

	count, err := inst.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc.Document})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPDF, err)
	}
	if count.PageCount == 0 {
		return nil, fmt.Errorf("%w: ページが無い", ErrInvalidPDF)
	}
	images := make([][]byte, 0, count.PageCount)
	for i := range count.PageCount {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		img, err := renderPage(inst, doc.Document, i)
		if err != nil {
			return nil, fmt.Errorf("%dページ目を画像にできない: %w", i+1, err)
		}
		images = append(images, img)
	}
	return images, nil
}

// renderPage は1ページをJPEGにする。
func renderPage(inst pdfium.Pdfium, doc references.FPDF_DOCUMENT, index int) ([]byte, error) {
	res, err := inst.RenderPageInDPI(&requests.RenderPageInDPI{
		DPI:  renderDPI,
		Page: requests.Page{ByIndex: &requests.PageByIndex{Document: doc, Index: index}},
	})
	if err != nil {
		return nil, err
	}
	// WebAssembly版の画素はCleanupまでしか使えない
	defer res.Cleanup()
	return encodeImage(res.Result.RenderedImage, 1)
}
