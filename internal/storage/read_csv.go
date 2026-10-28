package storage

import (
	"bufio"
	"encoding/csv"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/gofiber/fiber/v2/log"
)

// readCSVFile parses a human-edited, headerless CSV file line by line.
// parseLine returns nil for lines that carry no data (blank or comment lines).
// A line that fails to parse is logged and counted as a problem, so one bad
// row never hides the rest of the file.
func readCSVFile[T any](fsys fs.FS, name string, parseLine func(string) (*T, error)) ([]*T, int, error) {
	file, err := fsys.Open(name)
	if err != nil {
		log.Errorf("Unable to open %q: %v", name, err)
		return nil, 1, err
	}
	defer file.Close()

	return parseCSV(name, file, parseLine)
}

// parseCSV is the reader-based core of readCSVFile.
func parseCSV[T any](name string, r io.Reader, parseLine func(string) (*T, error)) ([]*T, int, error) {
	scanner := bufio.NewScanner(r)
	rows := make([]*T, 0)
	problems := 0

	for lineNo := 1; scanner.Scan(); lineNo++ {
		row, err := parseLine(scanner.Text())
		if err != nil {
			log.Errorf("%s line %d: %v", name, lineNo, err)
			problems++
			continue
		}
		if row != nil {
			rows = append(rows, row)
		}
	}

	if err := scanner.Err(); err != nil {
		log.Errorf("Failed to read %s: %v", name, err)
		return rows, problems + 1, err
	}
	return rows, problems, nil
}

// splitCSVLine returns the trimmed fields of one CSV line, or nil for blank
// lines and lines starting with "#" or "//".
func splitCSVLine(line string) ([]string, error) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "#") {
		return nil, nil
	}

	// Let the CSV parser handle quoting so filenames and comments can stay readable.
	reader := csv.NewReader(strings.NewReader(line))
	reader.TrimLeadingSpace = true
	fields, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("unable to parse line as csv: %w", err)
	}

	for i, field := range fields {
		fields[i] = strings.TrimSpace(field)
	}
	return fields, nil
}
