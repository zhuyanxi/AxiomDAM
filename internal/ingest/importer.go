package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/axiomdam/axiomdam/internal/datalock"
)

type Options struct {
	Source       string
	StateDir     string
	APIURL       string
	Token        string
	CollectionID string
	DryRun       bool
}

type Summary struct {
	Scanned   int   `json:"scanned"`
	Uploaded  int   `json:"uploaded"`
	Duplicate int   `json:"duplicate"`
	Resumed   int   `json:"resumed"`
	Failed    int   `json:"failed"`
	Bytes     int64 `json:"bytes"`
}

type session struct {
	MaxUploadBytes int64  `json:"max_upload_bytes"`
	LibraryID      string `json:"library_id"`
}

type uploadResponse struct {
	Asset struct {
		ID string `json:"id"`
	} `json:"asset"`
	Duplicate bool `json:"duplicate"`
}

var collectionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func Run(ctx context.Context, options Options, output io.Writer) (Summary, error) {
	if options.StateDir == "" {
		return Summary{}, errors.New("a persistent --state-dir is required for resumable imports")
	}
	root, files, err := Scan(ctx, options.Source, options.StateDir)
	if err != nil {
		return Summary{}, err
	}
	summary := Summary{Scanned: len(files)}
	for _, file := range files {
		summary.Bytes += file.Size
	}
	if options.DryRun {
		_, err := fmt.Fprintf(output, "Dry run: %d regular files, %d bytes; no files uploaded and no checkpoint written\n", summary.Scanned, summary.Bytes)
		return summary, err
	}
	if len(options.Token) < 32 {
		return Summary{}, errors.New("AXIOMDAM_TOKEN must contain at least 32 characters")
	}
	if options.CollectionID != "" && !collectionIDPattern.MatchString(options.CollectionID) {
		return Summary{}, errors.New("--collection-id must be a UUID")
	}
	apiURL, err := validateAPIURL(options.APIURL)
	if err != nil {
		return Summary{}, err
	}
	if err := ensureStateOutside(root, options.StateDir); err != nil {
		return Summary{}, err
	}
	if err := os.MkdirAll(options.StateDir, 0700); err != nil {
		return Summary{}, err
	}
	stateInfo, err := os.Stat(options.StateDir)
	if err != nil {
		return Summary{}, err
	}
	if !stateInfo.IsDir() || stateInfo.Mode().Perm()&0077 != 0 {
		return Summary{}, errors.New("state directory must be a private directory with mode 0700")
	}
	lock, err := datalock.Acquire(options.StateDir)
	if err != nil {
		return Summary{}, err
	}
	defer lock.Close()
	client := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: time.Minute}}
	maximum, libraryID, err := uploadLimit(ctx, client, apiURL, options.Token)
	if err != nil {
		return Summary{}, err
	}
	state, err := openCheckpoint(options.StateDir, checkpointHeader{
		Source: root, APIURL: apiURL, LibraryID: libraryID, CollectionID: options.CollectionID,
	})
	if err != nil {
		return Summary{}, err
	}
	defer state.Close()
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		if err := validFilename(filepath.Base(filepath.FromSlash(file.Relative))); err != nil {
			fmt.Fprintf(output, "Skipped %s: %v\n", file.Relative, err)
			summary.Failed++
			continue
		}
		if file.Size <= 0 {
			fmt.Fprintf(output, "Skipped %s: empty files are not imported\n", file.Relative)
			summary.Failed++
			continue
		}
		if file.Size > maximum {
			fmt.Fprintf(output, "Skipped %s: file exceeds the API upload limit\n", file.Relative)
			summary.Failed++
			continue
		}
		digest, err := digestSource(ctx, root, file)
		if err != nil {
			fmt.Fprintf(output, "Failed %s: source file could not be read consistently\n", file.Relative)
			summary.Failed++
			continue
		}
		previous, known := state.Entries[file.Relative]
		versionOf := ""
		if known {
			exists, err := assetExists(ctx, client, apiURL, options.Token, previous.AssetID)
			if err != nil {
				return summary, err
			}
			if exists {
				if previous.SHA256 == digest && previous.Size == file.Size {
					summary.Resumed++
					continue
				}
				if previous.Versionable {
					versionOf = previous.AssetID
				}
			}
		}
		result, err := upload(ctx, client, apiURL, options, root, file, digest, versionOf)
		if err != nil {
			fmt.Fprintf(output, "Failed %s: %v\n", file.Relative, err)
			summary.Failed++
			continue
		}
		if result.Duplicate {
			summary.Duplicate++
		} else {
			summary.Uploaded++
		}
		versionable := !result.Duplicate || (versionOf != "" && result.Asset.ID == versionOf)
		err = state.Append(checkpointRecord{Path: file.Relative, Size: file.Size, ModTime: file.ModTime,
			SHA256: digest, AssetID: result.Asset.ID, Versionable: versionable})
		if err != nil {
			return summary, fmt.Errorf("upload completed for %q but checkpoint could not be saved; rerunning is safe: %w", file.Relative, err)
		}
	}
	if summary.Failed > 0 {
		return summary, fmt.Errorf("%d of %d files failed; rerun this command to retry", summary.Failed, summary.Scanned)
	}
	_, err = fmt.Fprintf(output, "Import complete: %d uploaded, %d deduplicated, %d resumed, %d scanned (%d bytes)\n",
		summary.Uploaded, summary.Duplicate, summary.Resumed, summary.Scanned, summary.Bytes)
	return summary, err
}

func validateAPIURL(value string) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(value, "/"))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("--api-url must be an origin without credentials, path, query, or fragment")
	}
	host := strings.ToLower(parsed.Hostname())
	address := net.ParseIP(host)
	loopback := host == "localhost" || (address != nil && address.IsLoopback())
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && (loopback || host == "web")) {
		return "", errors.New("--api-url must use HTTPS except for localhost or the private Compose web service")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func uploadLimit(ctx context.Context, client *http.Client, origin, token string) (int64, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/session", nil)
	if err != nil {
		return 0, "", err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return 0, "", fmt.Errorf("cannot reach AxiomDAM API: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("AxiomDAM session check failed with HTTP %d", response.StatusCode)
	}
	var result session
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&result); err != nil || result.MaxUploadBytes < 1 || result.LibraryID == "" {
		return 0, "", errors.New("AxiomDAM returned an invalid upload limit or library identity")
	}
	return result.MaxUploadBytes, result.LibraryID, nil
}

func assetExists(ctx context.Context, client *http.Client, origin, token, id string) (bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/assets/"+id, nil)
	if err != nil {
		return false, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	switch response.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("checkpoint asset verification failed with HTTP %d", response.StatusCode)
	}
}

func digestSource(ctx context.Context, root string, source SourceFile) (string, error) {
	file, info, err := openSourceFile(root, source)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	count, err := io.Copy(digest, &contextReader{ctx: ctx, source: file})
	if err != nil {
		return "", err
	}
	if count != source.Size {
		return "", ErrSourceChanged
	}
	final, err := file.Stat()
	if err != nil || final.Size() != info.Size() || !final.ModTime().Equal(info.ModTime()) {
		return "", ErrSourceChanged
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func openSourceFile(root string, source SourceFile) (*os.File, os.FileInfo, error) {
	directory, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, err
	}
	file, err := directory.Open(filepath.FromSlash(source.Relative))
	closeErr := directory.Close()
	if err != nil {
		return nil, nil, errors.Join(err, closeErr)
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != source.Size || info.ModTime().UnixNano() != source.ModTime {
		file.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, ErrSourceChanged
	}
	return file, info, nil
}

func upload(ctx context.Context, client *http.Client, origin string, options Options, root string, source SourceFile, expectedHash, versionOf string) (uploadResponse, error) {
	file, info, err := openSourceFile(root, source)
	if err != nil {
		return uploadResponse{}, err
	}
	defer file.Close()
	pipeReader, pipeWriter := io.Pipe()
	multipartWriter := multipart.NewWriter(pipeWriter)
	producer := make(chan error, 1)
	calculated := sha256.New()
	go func() {
		part, err := multipartWriter.CreateFormFile("file", filepath.Base(filepath.FromSlash(source.Relative)))
		if err == nil {
			_, err = io.Copy(part, io.TeeReader(&contextReader{ctx: ctx, source: file}, calculated))
		}
		if err == nil {
			err = multipartWriter.Close()
		}
		if err != nil {
			pipeWriter.CloseWithError(err)
		} else {
			pipeWriter.Close()
		}
		producer <- err
	}()
	endpointPath := "/api/assets"
	if versionOf != "" {
		endpointPath += "/" + versionOf + "/versions"
	}
	endpoint, err := url.Parse(origin + endpointPath)
	if err != nil {
		pipeReader.CloseWithError(err)
		<-producer
		return uploadResponse{}, err
	}
	if options.CollectionID != "" {
		query := endpoint.Query()
		query.Set("collection_id", options.CollectionID)
		endpoint.RawQuery = query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), pipeReader)
	if err != nil {
		pipeReader.CloseWithError(err)
		<-producer
		return uploadResponse{}, err
	}
	request.Header.Set("Authorization", "Bearer "+options.Token)
	request.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	request.Header.Set("X-Content-SHA256", expectedHash)
	response, requestErr := client.Do(request)
	if requestErr != nil {
		pipeReader.CloseWithError(requestErr)
	}
	producerErr := <-producer
	if requestErr != nil {
		return uploadResponse{}, requestErr
	}
	if producerErr != nil {
		response.Body.Close()
		return uploadResponse{}, producerErr
	}
	if response.StatusCode == http.StatusConflict && versionOf != "" {
		response.Body.Close()
		return upload(ctx, client, origin, options, root, source, expectedHash, "")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusOK {
		return uploadResponse{}, fmt.Errorf("AxiomDAM rejected upload with HTTP %d", response.StatusCode)
	}
	var result uploadResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 256<<10)).Decode(&result); err != nil {
		return uploadResponse{}, errors.New("AxiomDAM returned an invalid upload response")
	}
	if result.Asset.ID == "" {
		return uploadResponse{}, errors.New("AxiomDAM upload response did not contain an asset ID")
	}
	final, err := file.Stat()
	if err != nil || final.Size() != info.Size() || !final.ModTime().Equal(info.ModTime()) || hex.EncodeToString(calculated.Sum(nil)) != expectedHash {
		return uploadResponse{}, ErrSourceChanged
	}
	if knownID := versionOf; knownID != "" && result.Asset.ID != knownID {
		return uploadResponse{}, errors.New("version upload returned a different asset identity")
	}
	return result, nil
}

func validFilename(filename string) error {
	if filename == "" || filename == "." || !utf8.ValidString(filename) || utf8.RuneCountInString(filename) > 240 {
		return errors.New("filename must contain 1 to 240 valid UTF-8 characters")
	}
	for _, character := range filename {
		if unicode.IsControl(character) {
			return errors.New("filename contains a control character")
		}
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	source io.Reader
}

func (reader *contextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.source.Read(buffer)
}
