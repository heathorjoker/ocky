// Command ockypage looks inside an ocky page file.
//
//	ockypage demo FILE    create FILE with a few sample slotted pages
//	ockypage FILE         list every page with a one-line summary
//	ockypage FILE ID      show page ID's header, slots and records
//	ockypage repair FILE  cut off a partial last page, as a database open would
//
// Listing and showing open the file read-only: they never change it, even
// when it has a partial last page. Only repair (and demo) write.
package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/heathorjoker/ocky/page"
	"github.com/heathorjoker/ocky/pager"
)

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) == 2 && args[0] == "demo":
		err = demo(args[1])
	case len(args) == 2 && args[0] == "repair":
		err = repair(args[1])
	case len(args) == 1:
		err = list(args[0])
	case len(args) == 2:
		err = show(args[0], args[1])
	default:
		fmt.Fprintln(os.Stderr, "usage:\n  ockypage demo FILE\n  ockypage FILE\n  ockypage FILE PAGE_ID\n  ockypage repair FILE")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ockypage:", err)
		os.Exit(1)
	}
}

// demo writes a small file to explore:
//
//	page 1  three records
//	page 2  same, then the middle one deleted: an empty slot and a hole
//	page 3  same as page 2, then one more insert that reuses the empty slot
//	page 4  allocated but never initialized
func demo(path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists; demo only creates new files", path)
	}
	pg, err := pager.Open(path)
	if err != nil {
		return err
	}
	defer pg.Close()

	pages := [][]func(page.Page){
		{ // page 1
			func(p page.Page) { p.Insert([]byte("alice=rome")) },
			func(p page.Page) { p.Insert([]byte("bob=paris")) },
			func(p page.Page) { p.Insert([]byte("carol=oslo")) },
		},
		{ // page 2: delete leaves an empty slot and a hole
			func(p page.Page) { p.Insert([]byte("dave=lima")) },
			func(p page.Page) { p.Insert([]byte("erin=cairo")) },
			func(p page.Page) { p.Insert([]byte("frank=quito")) },
			func(p page.Page) { p.Delete(1) },
		},
		{ // page 3: as page 2, then the empty slot is reused
			func(p page.Page) { p.Insert([]byte("dave=lima")) },
			func(p page.Page) { p.Insert([]byte("erin=cairo")) },
			func(p page.Page) { p.Insert([]byte("frank=quito")) },
			func(p page.Page) { p.Delete(1) },
			func(p page.Page) { p.Insert([]byte("gus=bern")) },
		},
	}
	for _, steps := range pages {
		id, err := pg.Allocate()
		if err != nil {
			return err
		}
		buf := make([]byte, pager.UsableSize)
		p := page.Init(buf)
		for _, step := range steps {
			step(p)
		}
		if err := pg.WritePage(id, buf); err != nil {
			return err
		}
	}
	if _, err := pg.Allocate(); err != nil { // page 4: blank, never initialized
		return err
	}
	if err := pg.Sync(); err != nil {
		return err
	}
	fmt.Printf("created %s with %d pages\n", path, pg.NumPages())
	return nil
}

// list prints one line per page.
func list(path string) error {
	pg, err := pager.OpenReadOnly(path)
	if err != nil {
		return err
	}
	defer pg.Close()
	reportStray(pg)

	fmt.Printf("%s: %d pages of %d bytes\n", path, pg.NumPages(), pager.PageSize)
	for id := pager.PageID(0); uint32(id) < pg.NumPages(); id++ {
		fmt.Printf("  page %-4d %s\n", id, summary(pg, id))
	}
	return nil
}

func summary(pg *pager.Pager, id pager.PageID) string {
	if id == pager.HeaderPage {
		if pg.Root() != 0 {
			return fmt.Sprintf("file header, tree root = page %d", pg.Root())
		}
		return "file header"
	}
	buf, err := pg.ReadPage(id)
	if err != nil {
		return "ERROR: " + err.Error()
	}
	p, err := page.Wrap(buf)
	if err != nil {
		if isZero(buf) {
			return "blank (allocated, not initialized)"
		}
		return "not a slotted page: " + err.Error()
	}
	live := 0
	for i := range p.NumSlots() {
		if _, err := p.Get(i); err == nil {
			live++
		}
	}
	return fmt.Sprintf("slotted: %d slots (%d live), %d bytes free", p.NumSlots(), live, p.FreeSpace())
}

// show prints one page in detail.
func show(path, idArg string) error {
	n, err := strconv.ParseUint(idArg, 10, 32)
	if err != nil {
		return fmt.Errorf("page id %q: not a number", idArg)
	}
	id := pager.PageID(n)

	pg, err := pager.OpenReadOnly(path)
	if err != nil {
		return err
	}
	defer pg.Close()
	reportStray(pg)

	buf, err := pg.ReadPage(id)
	if err != nil {
		return err
	}
	fmt.Printf("page %d (file bytes %d..%d)\n", id, int64(id)*pager.PageSize, int64(id+1)*pager.PageSize)
	if id == pager.HeaderPage {
		fmt.Printf("  file header: magic %q, rest shown as hex\n  % x\n", buf[0:8], buf[0:20])
		return nil
	}
	p, err := page.Wrap(buf)
	if err != nil {
		if isZero(buf) {
			fmt.Println("  blank: all zeros, allocated but never initialized as a slotted page")
			return nil
		}
		return err
	}
	slotsEnd := 4 + 4*p.NumSlots()
	freeEnd := int(buf[2])<<8 | int(buf[3])
	gap := freeEnd - slotsEnd
	fmt.Printf("  header:  numSlots=%d  freeEnd=%d\n", p.NumSlots(), freeEnd)
	fmt.Printf("  slots:   bytes 4..%d\n", slotsEnd)
	fmt.Printf("  gap:     bytes %d..%d (%d bytes)\n", slotsEnd, freeEnd, gap)
	fmt.Printf("  records: bytes %d..%d\n", freeEnd, len(buf))
	fmt.Printf("  free:    %d bytes = gap %d + holes %d\n", p.FreeSpace(), gap, p.FreeSpace()-gap)
	fmt.Println("  slot  offset  length  record")
	for i := range p.NumSlots() {
		s := buf[4+4*i:]
		off, length := int(s[0])<<8|int(s[1]), int(s[2])<<8|int(s[3])
		rec, err := p.Get(i)
		switch {
		case errors.Is(err, page.ErrDeleted):
			fmt.Printf("  %4d  %6s  %6s  (empty)\n", i, "-", "-")
		case err != nil:
			return err
		default:
			fmt.Printf("  %4d  %6d  %6d  %q\n", i, off, length, rec)
		}
	}
	return nil
}

// repair opens the file the normal way, which cuts off a partial last page,
// and says what it did. pager.Open would create a missing file, so check
// first: repairing a file that is not there is a mistake, not a new file.
func repair(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	pg, err := pager.Open(path)
	if err != nil {
		return err
	}
	defer pg.Close()
	if n := pg.RecoveredBytes(); n > 0 {
		fmt.Printf("removed %d bytes of a partial last page; %s now has %d pages\n", n, path, pg.NumPages())
	} else {
		fmt.Printf("nothing to repair: %s has %d whole pages\n", path, pg.NumPages())
	}
	return nil
}

func reportStray(pg *pager.Pager) {
	if n := pg.StrayBytes(); n > 0 {
		fmt.Fprintf(os.Stderr, "warning: %d stray bytes after the last whole page (left in place; 'ockypage repair' removes them)\n", n)
	}
}

func isZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
