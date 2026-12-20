package features_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// parts holds each of the station page's three record reads (the board,
// the lifts, DB's board) until it is let go, and counts how many stand
// in a read at once.
type parts struct {
	mu      sync.Mutex
	in, top int
	started chan string
	release chan struct{}
}

func (p *parts) enter(name string) {
	p.mu.Lock()
	p.in++
	p.top = max(p.top, p.in)
	p.mu.Unlock()
	p.started <- name
	<-p.release
	p.mu.Lock()
	p.in--
	p.mu.Unlock()
}

type partsTransit struct {
	*trFake
	p *parts
}

func (f partsTransit) Departures(ctx context.Context, q transit.DepartureQuery, fams []string) ([]transit.Departure, error) {
	f.p.enter("departures")
	return f.trFake.Departures(ctx, q, fams)
}

func (f partsTransit) Facilities(ctx context.Context, id string, fams []string, at time.Time) ([]transit.Facility, error) {
	f.p.enter("facilities")
	return f.trFake.Facilities(ctx, id, fams, at)
}

type partsBoards struct {
	*boards
	p *parts
}

func (b partsBoards) TrainBoard(ctx context.Context, eva string, fams []string) (*transit.TrainBoard, error) {
	b.p.enter("train_board")
	return b.boards.TrainBoard(ctx, eva, fams)
}

func partsPage(readsAtOnce int, errs ...error) (*features.Service, *parts, access.Record) {
	eva := "8000001"
	f := pageFake()
	f.record.EVANo = &eva
	f.fake = &fake{}
	f.reg = append(slices.Clone(trRegister), access.Terms{Family: transit.TrainBoardFamily, Domain: "transit", UseClasses: all, Version: "v1"})
	b := &boards{}
	if len(errs) == 3 {
		f.depErr, f.facErr, b.err = errs[0], errs[1], errs[2]
	}
	p := &parts{started: make(chan string, 3), release: make(chan struct{})}
	svc := features.New(features.Repositories{Register: f, Transit: partsTransit{f, p}, TrainBoards: partsBoards{b, p}},
		features.Settings{Language: "en", AlertsRead: 12, PageLiftLimit: 500, PageBoardLimit: 1000, ReadsAtOnce: readsAtOnce}, func() time.Time { return now })
	return svc, p, key("commercial", []access.Scope{"transit"}, "t1", "a1", "a2", transit.TrainBoardFamily)
}

// LCP 3: the board, the lifts and DB's board each take the station's
// record alone, so the page reads them together: all three have started
// before any of them ends.
func TestStationPageReadsItsRecordsPartsTogether(t *testing.T) {
	svc, p, k := partsPage(0)
	done := make(chan error, 1)
	go func() {
		_, err := svc.StationPage(context.Background(), k, features.StationPageQuery{StationID: "8000001", Departures: 10})
		done <- err
	}()
	var got []string
	for range 3 {
		select {
		case n := <-p.started:
			got = append(got, n)
		case <-time.After(5 * time.Second):
			close(p.release)
			t.Fatalf("only %v started before any ended: the reads are not together", got)
		}
	}
	close(p.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"departures", "facilities", "train_board"}) || p.top != 3 {
		t.Errorf("started %v, at most %d at once", got, p.top)
	}
}

// Settings.ReadsAtOnce bounds them: at 1 they are read one at a time.
func TestStationPagePartsKeepReadsAtOnce(t *testing.T) {
	svc, p, k := partsPage(1)
	close(p.release)
	go func() {
		for range p.started {
		}
	}()
	if _, err := svc.StationPage(context.Background(), k, features.StationPageQuery{StationID: "8000001", Departures: 10}); err != nil {
		t.Fatal(err)
	}
	close(p.started)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.top != 1 {
		t.Errorf("%d at once, want 1", p.top)
	}
}

// The answer's error is the one the reads gave in their old order: the
// board's before the lifts', the lifts' before DB's board's.
func TestStationPagePartsFailInTheirOrder(t *testing.T) {
	errFac, errDB := errors.New("lifts"), errors.New("db board")
	for name, c := range map[string]struct {
		dep, fac, db error
		want         error
	}{
		"board first": {dep: errStore, fac: errFac, db: errDB, want: errStore},
		"lifts next":  {fac: errFac, db: errDB, want: errFac},
		"DB's last":   {db: errDB, want: errDB},
	} {
		svc, p, k := partsPage(0, c.dep, c.fac, c.db)
		close(p.release)
		go func() {
			for range p.started {
			}
		}()
		if _, err := svc.StationPage(context.Background(), k, features.StationPageQuery{StationID: "8000001", Departures: 10}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		close(p.started)
	}
}
