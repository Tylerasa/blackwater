package corpus

import (
	"database/sql"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// typedstream wraps text the way macOS archives an NSAttributedString in
// chat.db's attributedBody column (enough of it for the decoder).
func typedstream(text string) []byte {
	b := []byte("\x04\x0bstreamtyped\x81\xe8\x03\x84\x01@\x84\x84\x84\x12NSAttributedString\x00\x84\x84\x08NSObject\x00\x85\x92\x84\x84\x84\x08NSString\x01\x94\x84\x01+")
	switch n := len(text); {
	case n < 0x80:
		b = append(b, byte(n))
	case n <= 0xffff:
		b = append(b, 0x81, 0, 0)
		binary.LittleEndian.PutUint16(b[len(b)-2:], uint16(n))
	default:
		b = append(b, 0x82, 0, 0, 0, 0)
		binary.LittleEndian.PutUint32(b[len(b)-4:], uint32(n))
	}
	b = append(b, text...)
	return append(b, "\x86\x84\x02iI\x01\x0d\x92\x84\x84\x84\x0cNSDictionary"...)
}

func TestAttributedBodyText(t *testing.T) {
	long := strings.Repeat("Payment for GHS 3.00 to JOHN DOE. ", 12) // > 255 bytes: 0x81 length
	for _, want := range []string{"Short one.", long} {
		if got := attributedBodyText(typedstream(want)); got != want {
			t.Errorf("decoded %q, want %q", got, want)
		}
	}
	for _, junk := range [][]byte{nil, []byte("no marker"), []byte("NSString\x01\x94")} {
		if got := attributedBodyText(junk); got != "" {
			t.Errorf("junk %q decoded to %q", junk, got)
		}
	}
}

func TestOpenMessagesDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	when := func(s string) int64 {
		ts, _ := time.Parse(time.RFC3339, s)
		return ts.Sub(appleEpoch).Nanoseconds()
	}
	for _, q := range []string{
		`CREATE TABLE handle (ROWID INTEGER PRIMARY KEY, id TEXT)`,
		`CREATE TABLE message (ROWID INTEGER PRIMARY KEY, text TEXT, attributedBody BLOB,
		  handle_id INTEGER, date INTEGER, is_from_me INTEGER, service TEXT)`,
		`INSERT INTO handle VALUES (1, 'MobileMoney'), (2, 'ECOBANK'), (3, '+233244000000')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(text any, body []byte, handle int, date string, fromMe int, service string) {
		if _, err := db.Exec(`INSERT INTO message (text, attributedBody, handle_id, date, is_from_me, service) VALUES (?, ?, ?, ?, ?, ?)`,
			text, body, handle, when(date), fromMe, service); err != nil {
			t.Fatal(err)
		}
	}
	insert(nil, typedstream("Payment for GHS3.00 to JOHN DOE. Transaction Id: 50000000001."), 1, "2025-02-09T09:57:48Z", 0, "SMS")
	insert("GHS 50.00 Debited from ac ***0000 on 29-OCT-26.", nil, 2, "2026-10-29T08:00:00Z", 0, "SMS") // older rows keep text
	insert(nil, typedstream("Personal chat, never read"), 3, "2025-03-01T10:00:00Z", 0, "SMS")
	insert(nil, typedstream("Sent by me"), 1, "2025-03-02T10:00:00Z", 1, "SMS")
	insert(nil, typedstream("An iMessage"), 1, "2025-03-03T10:00:00Z", 0, "iMessage")
	db.Close()

	it, format, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if format != FormatMessagesDB {
		t.Fatalf("format: got %v, want FormatMessagesDB", format)
	}
	var got []Record
	for {
		r, ok := it.Next()
		if !ok {
			break
		}
		got = append(got, r)
	}
	if err := it.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want only the 2 received SMS from allowlisted senders, got %d: %+v", len(got), got)
	}
	if got[0].Sender != "MobileMoney" || !strings.HasPrefix(got[0].Body, "Payment for GHS3.00") || got[0].Date != "2025-02-09T09:57:48Z" {
		t.Errorf("first record: %+v", got[0])
	}
	if got[1].Sender != "ECOBANK" || !strings.Contains(got[1].Body, "Debited") {
		t.Errorf("second record: %+v", got[1])
	}
}

func TestOpenOtherSQLiteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE transactions (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, _, err := Open(path, nil); err == nil || !strings.Contains(err.Error(), "not a Messages database") {
		t.Errorf("a non-Messages SQLite file should say so, got %v", err)
	}
}

func TestReadMessagesAfter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE handle (ROWID INTEGER PRIMARY KEY, id TEXT)`,
		`CREATE TABLE message (ROWID INTEGER PRIMARY KEY, text TEXT, attributedBody BLOB,
		  handle_id INTEGER, date INTEGER, is_from_me INTEGER, service TEXT)`,
		`INSERT INTO handle VALUES (1, 'MobileMoney'), (2, '+233244000000')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	add := func(handle int, text string) {
		if _, err := db.Exec(`INSERT INTO message (attributedBody, handle_id, date, is_from_me, service) VALUES (?, ?, ?, 0, 'SMS')`,
			typedstream(text), handle, time.Now().Sub(appleEpoch).Nanoseconds()); err != nil {
			t.Fatal(err)
		}
	}
	add(1, "first")
	add(2, "personal")

	recs, last, err := ReadMessagesAfter(path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Body != "first" || last != 1 {
		t.Fatalf("full read: got %d records, last ROWID %d", len(recs), last)
	}
	if recs, again, _ := ReadMessagesAfter(path, nil, last); len(recs) != 0 || again != last {
		t.Fatalf("nothing new: got %d records, last %d", len(recs), again)
	}
	add(1, "second")
	if recs, next, _ := ReadMessagesAfter(path, nil, last); len(recs) != 1 || recs[0].Body != "second" || next <= last {
		t.Fatalf("new SMS: got %+v, last %d", recs, next)
	}
}
