package corpus

// ---- macOS Messages database (chat.db) ----
//
// With Text Message Forwarding on, every SMS the iPhone receives also lands
// in ~/Library/Messages/chat.db on the Mac, so the whole history can be read
// without exporting anything. Reading it needs Full Disk Access for the app
// running ledger (Terminal, Zed, ...).
//
// Only received SMS from allowlisted senders are selected, in SQL, so
// personal conversations are never read. Recent macOS stores the text in
// `attributedBody` (an archived NSAttributedString) rather than `text`;
// attributedBodyText pulls the plain string out of it.

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// sqliteHeader starts every SQLite database file.
var sqliteHeader = []byte("SQLite format 3\x00")

// appleEpoch is 2001-01-01, the zero of chat.db's `date` column.
var appleEpoch = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

func newMessagesDBIterator(path string, allow map[string]bool) (*Iterator, Format, error) {
	db, rows, err := queryMessages(path, allow, 0)
	if err != nil {
		return nil, FormatUnknown, err
	}
	it := &Iterator{}
	done := func() { rows.Close(); db.Close() }
	it.next = func() (Record, bool, error) {
		for rows.Next() {
			r, _, err := scanMessage(rows)
			if err != nil {
				done()
				return Record{}, false, err
			}
			if r.Body == "" {
				continue
			}
			return r, true, nil
		}
		err := rows.Err()
		done()
		if err != nil {
			return Record{}, false, fmt.Errorf("corpus: messages: %w", err)
		}
		return Record{}, false, nil
	}
	return it, FormatMessagesDB, nil
}

// ReadMessagesAfter returns the received SMS from allowlisted senders with
// a ROWID above afterRowID, oldest first, and the highest ROWID read (or
// afterRowID if there was nothing new). Pass 0 for the whole history; pass
// the returned ROWID back to fetch only what arrived since.
func ReadMessagesAfter(path string, allowlist []string, afterRowID int64) ([]Record, int64, error) {
	db, rows, err := queryMessages(path, buildAllowSet(allowlist), afterRowID)
	if err != nil {
		return nil, afterRowID, err
	}
	defer db.Close()
	defer rows.Close()
	var out []Record
	last := afterRowID
	for rows.Next() {
		r, id, err := scanMessage(rows)
		if err != nil {
			return nil, afterRowID, err
		}
		last = max(last, id)
		if r.Body != "" {
			out = append(out, r)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, afterRowID, fmt.Errorf("corpus: messages: %w", err)
	}
	return out, last, nil
}

func queryMessages(path string, allow map[string]bool, afterRowID int64) (*sql.DB, *sql.Rows, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, nil, fmt.Errorf("corpus: open %s: %w", path, err)
	}
	query := `
SELECT m.ROWID, h.id, COALESCE(m.text, ''), m.attributedBody, m.date
FROM message m JOIN handle h ON m.handle_id = h.ROWID
WHERE m.is_from_me = 0 AND m.service = 'SMS' AND m.ROWID > ?`
	args := []any{afterRowID}
	if len(allow) > 0 {
		marks := make([]string, 0, len(allow))
		for s := range allow {
			marks = append(marks, "?")
			args = append(args, s)
		}
		query += ` AND lower(h.id) IN (` + strings.Join(marks, ",") + `)`
	}
	query += ` ORDER BY m.date, m.ROWID`
	rows, err := db.Query(query, args...)
	if err != nil {
		db.Close()
		if strings.Contains(err.Error(), "authorization denied") || strings.Contains(err.Error(), "unable to open") {
			return nil, nil, fmt.Errorf("corpus: %s: %w (give the app running ledger Full Disk Access in System Settings → Privacy & Security)", path, err)
		}
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil, fmt.Errorf("corpus: %s is a SQLite file but not a Messages database", path)
		}
		return nil, nil, fmt.Errorf("corpus: read %s: %w", path, err)
	}
	return db, rows, nil
}

// scanMessage reads one row of queryMessages. Body is "" when the row has
// no readable text.
func scanMessage(rows *sql.Rows) (Record, int64, error) {
	var id, date int64
	var sender, text string
	var attributed []byte
	if err := rows.Scan(&id, &sender, &text, &attributed, &date); err != nil {
		return Record{}, 0, fmt.Errorf("corpus: messages row: %w", err)
	}
	body := strings.TrimSpace(text)
	if body == "" {
		body = strings.TrimSpace(attributedBodyText(attributed))
	}
	return Record{Sender: sender, Body: body, Date: appleDate(date).Format(time.RFC3339)}, id, nil
}

// appleDate converts chat.db's `date`: nanoseconds since 2001-01-01 on
// current macOS, seconds on old databases.
func appleDate(v int64) time.Time {
	if v > 1e12 {
		return appleEpoch.Add(time.Duration(v)).UTC()
	}
	return appleEpoch.Add(time.Duration(v) * time.Second).UTC()
}

// attributedBodyText extracts the plain text from an archived
// NSAttributedString (Apple's "typedstream" format). The string follows the
// NSString class marker: five bytes of type info, then a length — one byte,
// or 0x81 + uint16 / 0x82 + uint32 little-endian — then the UTF-8 bytes.
// Returns "" if the blob doesn't have that shape.
func attributedBodyText(b []byte) string {
	i := bytes.Index(b, []byte("NSString"))
	if i < 0 {
		return ""
	}
	i += len("NSString") + 5
	if i >= len(b) {
		return ""
	}
	var n int
	switch b[i] {
	case 0x81:
		if i+3 > len(b) {
			return ""
		}
		n = int(binary.LittleEndian.Uint16(b[i+1:]))
		i += 3
	case 0x82:
		if i+5 > len(b) {
			return ""
		}
		n = int(binary.LittleEndian.Uint32(b[i+1:]))
		i += 5
	default:
		n = int(b[i])
		i++
	}
	if n <= 0 || i+n > len(b) {
		return ""
	}
	return string(b[i : i+n])
}
