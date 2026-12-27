package repository

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/review"
)

// The same form as History's dates, which git writes with %aI.
const isoDate = "2006-01-02T15:04:05-07:00"

// --line-porcelain repeats a commit's fields for every line, so each entry
// stands alone; the line's own text, after a tab, ends it.
func parseBlame(out string) ([]BlamedLine, error) {
	var (
		lines   []BlamedLine
		current *BlamedLine
		when    int64
		zone    *time.Location
	)
	for rest := out; rest != ""; {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		if current == nil {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				return nil, fmt.Errorf("unexpected blame header %q", line)
			}
			original, err := strconv.Atoi(fields[1])
			if err != nil {
				return nil, fmt.Errorf("unexpected blame header %q", line)
			}
			number, err := strconv.Atoi(fields[2])
			if err != nil {
				return nil, fmt.Errorf("unexpected blame header %q", line)
			}
			current = &BlamedLine{Number: number, OriginalLine: original, Commit: Commit{Revision: review.Revision(fields[0])}}
			when, zone = 0, time.UTC
			continue
		}
		if text, ended := strings.CutPrefix(line, "\t"); ended {
			current.Text = text
			current.Commit.Date = time.Unix(when, 0).In(zone).Format(isoDate)
			lines = append(lines, *current)
			current = nil
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		var err error
		switch key {
		case "author":
			current.Commit.Author = value
		case "summary":
			current.Commit.Subject = value
		case "author-time":
			when, err = strconv.ParseInt(value, 10, 64)
		case "author-tz":
			zone, err = parseZone(value)
		case "filename":
			current.OriginalPath, err = unquote(value)
		}
		if err != nil {
			return nil, fmt.Errorf("unexpected blame field %q", line)
		}
	}
	if current != nil {
		return nil, errors.New("the blame ends inside an entry")
	}
	return lines, nil
}

func parseZone(offset string) (*time.Location, error) {
	if len(offset) != len("+0000") || (offset[0] != '+' && offset[0] != '-') {
		return nil, fmt.Errorf("unexpected time zone %q", offset)
	}
	hours, err := strconv.Atoi(offset[1:3])
	if err != nil {
		return nil, err
	}
	minutes, err := strconv.Atoi(offset[3:])
	if err != nil {
		return nil, err
	}
	seconds := hours*3600 + minutes*60
	if offset[0] == '-' {
		seconds = -seconds
	}
	return time.FixedZone("", seconds), nil
}
