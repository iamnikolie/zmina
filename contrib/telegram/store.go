package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Every durable file of the hub is read by load and written by save, and by nothing else. A file reads only when it is
// exactly what save would have written for the value it decodes to: no null anywhere in it (the hub writes none: an empty
// list is [] or left out, never null, so a null is never a value of its own that decodes as nothing), decoded strictly into
// its type (a wrong type is an error of the decoder), no field the type does not have, encoded back byte for byte the same
// (so no field is missing, doubled or changed), and then the value's own check. Whatever fails any of these is Corrupt: the
// file is left as it is, byte for byte, and nothing that depends on it moves. No list of fields has to be kept complete
// by hand: a field added to a type is checked the moment it is there.

// Corrupt is a durable file that does not read as what the hub wrote. Path is the file, Why what was wrong with it.
type Corrupt struct {
	Path string
	Why  string
}

func (c *Corrupt) Error() string { return c.Path + ": " + c.Why }

// encode is the one form a durable value is written in: compact JSON, no HTML escaping, a newline last.
func encode(v any) ([]byte, error) {
	var b bytes.Buffer

	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)

	if err := enc.Encode(v); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

// noNull refuses JSON that holds a null anywhere: decoded, a null is the zero value, so a list or a map that is null reads
// as one that is empty and encodes back as it came, and the byte-for-byte check alone would let it through.
func noNull(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err
		}

		if tok == nil {
			return errors.New("a null (the hub writes none)")
		}
	}
}

// decodeStrict reads data as one T, refusing a null anywhere, a field T does not have and anything after the value, and
// refusing a value that does not encode back to data byte for byte.
func decodeStrict[T any](data []byte) (T, error) {
	var v T

	if err := noNull(data); err != nil {
		return v, err
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&v); err != nil {
		return v, err
	}

	if dec.More() {
		return v, errors.New("more than one value")
	}

	again, err := encode(v)
	if err != nil {
		return v, err
	}

	if !bytes.Equal(again, data) {
		return v, errors.New("not in the form the hub writes (a field missing, null, doubled, reordered or changed by hand)")
	}

	return v, nil
}

// load reads the file at path as a T and runs check on it. A file that is not there is fs.ErrNotExist (wrapped); one
// that cannot be read is that error; one that reads but is not what save would write, or fails check, is *Corrupt.
func load[T any](path string, check func(T) error) (T, error) {
	var zero T

	data, err := os.ReadFile(path)
	if err != nil {
		return zero, err
	}

	v, err := decodeStrict[T](data)
	if err != nil {
		return zero, &Corrupt{Path: path, Why: err.Error()}
	}

	if check != nil {
		if err := check(v); err != nil {
			return zero, &Corrupt{Path: path, Why: err.Error()}
		}
	}

	return v, nil
}

// save writes v to path in its one form, mode 0600, through a temporary file renamed over it and synced, so a reader
// sees the old file or the new one, never a part. check runs first, and a form with a null is refused: the hub never writes
// what it would refuse to read.
func save[T any](path string, v T, check func(T) error) error {
	if check != nil {
		if err := check(v); err != nil {
			return fmt.Errorf("%s: refusing to write: %w", path, err)
		}
	}

	data, err := encode(v)
	if err != nil {
		return err
	}

	if err := noNull(data); err != nil {
		return fmt.Errorf("%s: refusing to write: %w", path, err)
	}

	return writeFile(path, data)
}

// writeFile puts data at path atomically: a private temporary file in the same directory, synced, renamed over path,
// and the directory synced.
func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}

	tmp := f.Name()
	ok := false

	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()

	if _, err := f.Write(data); err != nil {
		_ = f.Close()

		return err
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()

		return err
	}

	if err := f.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmp, path); err != nil {
		return err
	}

	ok = true

	syncDir(dir)

	return nil
}

// syncDir makes a rename in dir durable where the system allows it.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}

	_ = d.Sync()
	_ = d.Close()
}

// missing reports whether err says the file is not there.
func missing(err error) bool { return errors.Is(err, fs.ErrNotExist) }
