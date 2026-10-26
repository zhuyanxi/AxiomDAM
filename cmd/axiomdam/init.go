package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

func initialize(arguments []string, output io.Writer) error {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(output)
	path := flags.String("path", ".env", "configuration file to create")
	port := flags.Int("port", 8080, "local application port")
	databasePort := flags.Int("database-port", 54328, "local Postgres port")
	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *port < 1 || *port > 65535 || *databasePort < 1 || *databasePort > 65535 || *databasePort == *port {
		return errors.New("specify distinct application and database ports between 1 and 65535")
	}
	token, err := randomCredential()
	if err != nil {
		return err
	}
	password, err := randomCredential()
	if err != nil {
		return err
	}
	file, err := os.OpenFile(*path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return errors.New("configuration already exists; refusing to replace credentials")
	}
	if err != nil {
		return err
	}
	_, writeError := fmt.Fprintf(file, `AXIOMDAM_TOKEN=%s
POSTGRES_PASSWORD=%s
AXIOMDAM_PORT=%d
POSTGRES_PORT=%d
AXIOMDAM_PUBLIC_URL=http://localhost:%d
AXIOMDAM_ADDR=127.0.0.1:%d
AXIOMDAM_DATA_DIR=./data
AXIOMDAM_MAX_UPLOAD_MB=512
DATABASE_URL=postgres://axiomdam:%s@127.0.0.1:%d/axiomdam?sslmode=disable
`, token, password, *port, *databasePort, *port, *port, password, *databasePort)
	closeError := file.Close()
	if writeError != nil || closeError != nil {
		_ = os.Remove(*path)
		return errors.New("could not write configuration")
	}
	_, err = fmt.Fprintf(output, "Created %s (0600). Access key is stored in AXIOMDAM_TOKEN.\n", *path)
	return err
}

func randomCredential() (string, error) {
	var buffer [32]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer[:]), nil
}
