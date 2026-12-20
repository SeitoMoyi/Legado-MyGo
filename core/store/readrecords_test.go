package store

import (
	"sync"
	"testing"
)

func TestReadRecordsAggregateAndMutate(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := s.AddReadTime("device-a", "书甲", 60_000, 100); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReadTime("device-a", "书甲", 30_000, 200); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReadTime("device-b", "书甲", 15_000, 300); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReadTime("device-a", "书乙", 120_000, 400); err != nil {
		t.Fatal(err)
	}

	all, err := s.ReadRecords("")
	if err != nil || len(all) != 2 {
		t.Fatalf("ReadRecords = %+v, %v", all, err)
	}
	if all[0] != (ReadRecord{"书乙", 120_000, 400}) || all[1] != (ReadRecord{"书甲", 105_000, 300}) {
		t.Fatalf("summaries = %+v", all)
	}
	searched, err := s.ReadRecords("甲")
	if err != nil || len(searched) != 1 || searched[0].BookName != "书甲" || searched[0].ReadTime != 105_000 {
		t.Fatalf("search = %+v, %v", searched, err)
	}
	if total, err := s.ReadRecordsTotal(); err != nil || total != 225_000 {
		t.Fatalf("total = %d, %v", total, err)
	}
	if total, err := s.ReadTimeForBook("书甲"); err != nil || total != 105_000 {
		t.Fatalf("book total = %d, %v", total, err)
	}

	if err := s.DeleteReadRecord("书甲"); err != nil {
		t.Fatal(err)
	}
	if total, err := s.ReadTimeForBook("书甲"); err != nil || total != 0 {
		t.Fatalf("book total after delete = %d, %v", total, err)
	}
	if err := s.ClearReadRecords(); err != nil {
		t.Fatal(err)
	}
	if records, err := s.ReadRecords(""); err != nil || len(records) != 0 {
		t.Fatalf("records after clear = %+v, %v", records, err)
	}
}

func TestAddReadTimeIsAtomic(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	const workers = 24
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.AddReadTime("device-a", "并发书", 1_000, int64(1000+i)); err != nil {
				t.Errorf("AddReadTime: %v", err)
			}
		}()
	}
	wg.Wait()
	total, err := s.ReadTimeForBook("并发书")
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(workers * 1_000); total != want {
		t.Fatalf("atomic total = %d, want %d", total, want)
	}
	records, err := s.ReadRecords("")
	if err != nil || len(records) != 1 || records[0].LastRead != int64(1000+workers-1) {
		t.Fatalf("record = %+v, %v", records, err)
	}
}

func TestAddReadTimeRejectsInvalidInput(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for i, args := range [][4]any{
		{"", "书", int64(1), int64(1)},
		{"device", "", int64(1), int64(1)},
		{"device", "书", int64(-1), int64(1)},
	} {
		err := s.AddReadTime(args[0].(string), args[1].(string), args[2].(int64), args[3].(int64))
		if err == nil {
			t.Errorf("case %d accepted: %v", i, args)
		}
	}
	if records, err := s.ReadRecords(""); err != nil || len(records) != 0 {
		t.Fatalf("invalid writes changed records: %+v, %v", records, err)
	}

	if err := s.AddReadTime("device", "书", 0, 1); err != nil {
		t.Fatal(err)
	}
	if records, err := s.ReadRecords(""); err != nil || len(records) != 0 {
		t.Fatalf("zero write changed records: %+v, %v", records, err)
	}
}
