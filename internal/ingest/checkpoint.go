package ingest

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const checkpointVersion = 2

type checkpointHeader struct {
	Type         string `json:"type"`
	Version      int    `json:"version"`
	Source       string `json:"source"`
	APIURL       string `json:"api_url"`
	LibraryID    string `json:"library_id"`
	CollectionID string `json:"collection_id"`
}

type checkpointRecord struct {
	Type        string `json:"type"`
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	ModTime     int64  `json:"mod_time_ns"`
	SHA256      string `json:"sha256"`
	AssetID     string `json:"asset_id"`
	Versionable bool   `json:"versionable"`
}

type checkpoint struct {
	file    *os.File
	Entries map[string]checkpointRecord
}

func openCheckpoint(directory string, expected checkpointHeader) (*checkpoint, error) {
	path := filepath.Join(directory, "checkpoint.jsonl")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if info.Mode().Perm()&0077 != 0 {
		file.Close()
		return nil, errors.New("checkpoint must not be accessible to group or other users")
	}
	checkpoint := &checkpoint{file: file, Entries: map[string]checkpointRecord{}}
	reader := bufio.NewReader(file)
	validBytes := int64(0)
	lineNumber := 0
	for {
		line, readError := reader.ReadBytes('\n')
		if len(line) > 1<<20 {
			file.Close()
			return nil, errors.New("checkpoint line exceeds 1 MiB")
		}
		if len(line) > 0 && line[len(line)-1] != '\n' && readError == io.EOF {
			if err := file.Truncate(validBytes); err != nil {
				file.Close()
				return nil, err
			}
			break
		}
		if len(line) > 0 {
			lineNumber++
			if lineNumber == 1 {
				var header checkpointHeader
				if err := json.Unmarshal(line, &header); err != nil || header.Type != "header" || header.Version != checkpointVersion ||
					header.Source != expected.Source || header.APIURL != expected.APIURL || header.LibraryID != expected.LibraryID || header.CollectionID != expected.CollectionID {
					file.Close()
					return nil, errors.New("checkpoint belongs to a different source folder or version")
				}
			} else {
				var record checkpointRecord
				if err := json.Unmarshal(line, &record); err != nil || record.Type != "file" || record.Path == "" || record.AssetID == "" || len(record.SHA256) != 64 {
					file.Close()
					return nil, errors.New("checkpoint contains an invalid completed-file record")
				}
				checkpoint.Entries[record.Path] = record
			}
			validBytes += int64(len(line))
		}
		if readError == io.EOF {
			break
		}
		if readError != nil {
			file.Close()
			return nil, readError
		}
	}
	if lineNumber == 0 {
		expected.Type = "header"
		expected.Version = checkpointVersion
		if err := writeLine(file, expected); err != nil {
			file.Close()
			return nil, err
		}
	}
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		file.Close()
		return nil, err
	}
	return checkpoint, nil
}

func (checkpoint *checkpoint) Append(record checkpointRecord) error {
	record.Type = "file"
	if err := writeLine(checkpoint.file, record); err != nil {
		return err
	}
	if err := checkpoint.file.Sync(); err != nil {
		return err
	}
	checkpoint.Entries[record.Path] = record
	return nil
}

func (checkpoint *checkpoint) Close() error {
	return checkpoint.file.Close()
}

func writeLine(file *os.File, value any) error {
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	for len(line) > 0 {
		written, err := file.Write(line)
		if err != nil {
			return err
		}
		line = line[written:]
	}
	return nil
}
