package store

import (
	"database/sql"
	"errors"
	"strings"
)

// ReadRecord is the reading time of one book, summed over all devices.
type ReadRecord struct {
	BookName string
	ReadTime int64
	LastRead int64
}

// AddReadTime atomically adds time to this device's row for a book.
func (s *Store) AddReadTime(deviceID, bookName string, milliseconds, lastRead int64) error {
	if strings.TrimSpace(deviceID) == "" || strings.TrimSpace(bookName) == "" {
		return errors.New("device and book name are required")
	}
	if milliseconds < 0 {
		return errors.New("reading time cannot be negative")
	}
	if milliseconds == 0 {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO read_records (device_id, book_name, read_time, last_read)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(device_id, book_name) DO UPDATE SET
			read_time = read_records.read_time + excluded.read_time,
			last_read = MAX(read_records.last_read, excluded.last_read)`,
		deviceID, bookName, milliseconds, lastRead)
	return err
}

// ReadRecords lists reading time by book, summed over devices. A non-empty
// search matches book names the same way Android's LIKE query does.
func (s *Store) ReadRecords(search string) ([]ReadRecord, error) {
	where := ""
	var args []any
	if search != "" {
		where = "WHERE book_name LIKE '%' || ? || '%' "
		args = append(args, search)
	}
	return query(s.db, "SELECT book_name, SUM(read_time), MAX(last_read) FROM read_records "+where+
		"GROUP BY book_name ORDER BY book_name COLLATE NOCASE",
		func(rows *sql.Rows) (ReadRecord, error) {
			var record ReadRecord
			err := rows.Scan(&record.BookName, &record.ReadTime, &record.LastRead)
			return record, err
		}, args...)
}

// ReadRecordsTotal returns the reading time of every device and book.
func (s *Store) ReadRecordsTotal() (total int64, err error) {
	err = s.db.QueryRow("SELECT COALESCE(SUM(read_time), 0) FROM read_records").Scan(&total)
	return
}

// ReadTimeForBook returns the reading time of one book over every device.
func (s *Store) ReadTimeForBook(bookName string) (total int64, err error) {
	err = s.db.QueryRow("SELECT COALESCE(SUM(read_time), 0) FROM read_records WHERE book_name = ?", bookName).Scan(&total)
	return
}

// DeleteReadRecord removes a book's records from every device.
func (s *Store) DeleteReadRecord(bookName string) error {
	_, err := s.db.Exec("DELETE FROM read_records WHERE book_name = ?", bookName)
	return err
}

// ClearReadRecords removes all reading records, including other devices'.
func (s *Store) ClearReadRecords() error {
	_, err := s.db.Exec("DELETE FROM read_records")
	return err
}
