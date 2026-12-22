package receipt

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"
)

// Status はレシートの読み取りの状態。
type Status string

const (
	StatusWaiting Status = "waiting"
	StatusReading Status = "reading"
	StatusDone    Status = "done"
	StatusFailed  Status = "failed"
)

// maxQueueBytes は保持する画像の合計の上限(バイト)。
const maxQueueBytes = 200 << 20

var (
	// ErrQueueFull は保持する画像の合計が上限を超えることを表す。
	ErrQueueFull = errors.New("取り込み中のレシートが多すぎる")
	// ErrNotFound は指定のレシートが無いことを表す。
	ErrNotFound = errors.New("レシートが無い")
	// ErrNotFailed は失敗していないレシートを再試行しようとしたことを表す。
	ErrNotFailed = errors.New("失敗したレシートではない")
)

// Job は取り込んだレシート1枚の状態。
type Job struct {
	ID     int64  `json:"id"`
	Status Status `json:"status"`
	// Error は失敗の理由。失敗のときだけ入る。
	Error string `json:"error,omitempty"`
	// Receipt は読み取り結果。読み取り済みのときだけ入る。
	Receipt *Receipt `json:"receipt,omitempty"`
}

type queueItem struct {
	job    Job
	image  []byte
	cancel context.CancelFunc // 読み取り中だけ入る
}

// Queue は取り込んだレシートをメモリに持ち、1枚ずつ順に読み取る。
type Queue struct {
	reader   *Reader
	maxBytes int
	stop     context.CancelFunc
	wake     chan struct{}

	mu     sync.Mutex
	items  []*queueItem // 取り込んだ順
	bytes  int
	nextID int64
}

// NewQueue は読み取りを始めたQueueを返す。使い終わったら Close で止める。
func NewQueue(r *Reader) *Queue {
	ctx, stop := context.WithCancel(context.Background())
	q := &Queue{
		reader:   r,
		maxBytes: maxQueueBytes,
		stop:     stop,
		wake:     make(chan struct{}, 1),
		// 再起動の前から開いている画面が、別のレシートを同じIDで操作しないようにする
		nextID: time.Now().UnixMilli(),
	}
	go q.run(ctx)
	return q
}

// Close は読み取りを止める。
func (q *Queue) Close() { q.stop() }

// Add はファイルを取り込み、追加したレシートを返す。ctype は中身から判定した形式。
// 画像は1枚、PDF(application/pdf)はページごとに1枚とする。
func (q *Queue) Add(ctx context.Context, data []byte, ctype string) ([]Job, error) {
	var images [][]byte
	if ctype == "application/pdf" {
		var err error
		if images, err = renderPDF(ctx, data); err != nil {
			return nil, err
		}
	} else {
		img, err := prepareImage(data)
		if err != nil {
			return nil, err
		}
		images = [][]byte{img}
	}
	size := 0
	for _, img := range images {
		size += len(img)
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.bytes+size > q.maxBytes {
		return nil, ErrQueueFull
	}
	q.bytes += size
	added := make([]Job, 0, len(images))
	for _, img := range images {
		it := &queueItem{job: Job{ID: q.nextID, Status: StatusWaiting}, image: img}
		q.nextID++
		q.items = append(q.items, it)
		added = append(added, it.job)
	}
	q.notify()
	return added, nil
}

// List は取り込んだ順にレシートを返す。
func (q *Queue) List() []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	list := make([]Job, 0, len(q.items))
	for _, it := range q.items {
		list = append(list, it.job)
	}
	return list
}

// Image はレシートの画像(JPEG)を返す。
func (q *Queue) Image(id int64) ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := q.index(id)
	if i < 0 {
		return nil, ErrNotFound
	}
	return q.items[i].image, nil
}

// Retry は失敗したレシートを読み取り待ちに戻す。
func (q *Queue) Retry(id int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := q.index(id)
	if i < 0 {
		return ErrNotFound
	}
	it := q.items[i]
	if it.job.Status != StatusFailed {
		return ErrNotFailed
	}
	it.job.Status = StatusWaiting
	it.job.Error = ""
	q.notify()
	return nil
}

// Delete はレシートを画像ごと消す。読み取り中なら中断する。
func (q *Queue) Delete(id int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := q.index(id)
	if i < 0 {
		return ErrNotFound
	}
	it := q.items[i]
	if it.cancel != nil {
		it.cancel()
	}
	q.bytes -= len(it.image)
	q.items = append(q.items[:i:i], q.items[i+1:]...)
	return nil
}

// index は id の位置を返す。無ければ -1。q.mu を取ってから呼ぶ。
func (q *Queue) index(id int64) int {
	for i, it := range q.items {
		if it.job.ID == id {
			return i
		}
	}
	return -1
}

// notify は読み取り待ちが増えたことを run に知らせる。
func (q *Queue) notify() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *Queue) run(ctx context.Context) {
	for ctx.Err() == nil {
		if q.readNext(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-q.wake:
		}
	}
}

// readNext は待っているレシートを1枚読み取る。待っているものが無ければ false を返す。
func (q *Queue) readNext(ctx context.Context) bool {
	q.mu.Lock()
	var it *queueItem
	for _, x := range q.items {
		if x.job.Status == StatusWaiting {
			it = x
			break
		}
	}
	if it == nil {
		q.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	it.job.Status = StatusReading
	it.cancel = cancel
	q.mu.Unlock()

	rc, err := q.reader.Read(ctx, it.image)

	q.mu.Lock()
	defer q.mu.Unlock()
	it.cancel = nil
	switch {
	case ctx.Err() != nil: // 消されたか、終了する
	case err != nil:
		log.Printf("レシートを読み取れない: %v", err)
		it.job.Status = StatusFailed
		it.job.Error = err.Error()
	default:
		it.job.Status = StatusDone
		it.job.Receipt = &rc
	}
	return true
}
