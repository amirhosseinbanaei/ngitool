package apply

import (
	"context"
	"errors"
	"testing"

	"github.com/amirhosseinbanaei/NgiTool/internal/driver"
	"github.com/amirhosseinbanaei/NgiTool/internal/model"
)

// interruptingDriver presses Ctrl-C while nginx -t runs.
type interruptingDriver struct {
	*fakeDriver
	took bool
}

func (d *interruptingDriver) Test(ctx context.Context) (driver.Result, error) {
	d.took = Interrupt()
	return d.fakeDriver.Test(ctx)
}

func TestCtrlCDuringATransactionRestoresTheSnapshot(t *testing.T) {
	f := newFixture(t)
	if _, err := f.run(f.next("app.example.com", "container:web-1:3000"), Opts{Yes: true}); err != nil {
		t.Fatal(err)
	}
	before := f.files()
	if Interrupt() {
		t.Fatal("no transaction runs: Interrupt must report false so the CLI exits at once")
	}
	drv := &interruptingDriver{fakeDriver: f.drv}
	d := f.deps()
	d.Driver = drv
	reloads := f.drv.nReload
	_, err := Run(context.Background(), d, Change{Report: f.rep, Instance: f.in, Before: f.st, Next: f.next("b.example.com", "container:web-2:3000")}, Opts{Yes: true})
	if !drv.took {
		t.Fatal("Interrupt during the transaction must be taken")
	}
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("want ErrInterrupted, got %v", err)
	}
	if !equal(before, f.files()) {
		t.Errorf("files not restored after Ctrl-C:\nbefore %v\nafter  %v", keys(before), keys(f.files()))
	}
	if f.drv.nReload != reloads {
		t.Error("nothing may reload after Ctrl-C before the reload step")
	}
	if st, _ := model.Load(f.p); len(st.Routes) != 1 {
		t.Errorf("state must not be saved: %d routes", len(st.Routes))
	}
	WaitIdle() // returns: the transaction is over
}
