package unlockagent

import (
	"encoding/binary"
	"io"
)

// One request and one response per connection. The fixed binary frame never
// stringifies a passphrase. Sizes must be checked before allocating or reading.
const (
	magic        = "TUA1"
	requestSize  = len(magic) + 1 + len(cacheKey{}) + 4
	responseSize = len(magic) + 1 + 4

	opLookup     = 1
	opStore      = 2
	opInvalidate = 3

	statusOK      = 0
	statusMiss    = 1
	statusBad     = 2
	statusClosing = 3
)

func roundTrip(conn io.ReadWriter, op byte, key cacheKey, payload []byte) ([]byte, error) {
	var request [requestSize]byte
	copy(request[:], magic)
	request[4] = op
	copy(request[5:], key[:])
	binary.BigEndian.PutUint32(request[requestSize-4:], uint32(len(payload)))
	if err := writeAll(conn, request[:]); err != nil {
		return nil, err
	}
	if err := writeAll(conn, payload); err != nil {
		return nil, err
	}

	var response [responseSize]byte
	if _, err := io.ReadFull(conn, response[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(response[5:])
	status := response[4]
	if string(response[:4]) != magic || n > maxPassphrase || (n != 0 && (status != statusOK || op != opLookup)) {
		return nil, errProto
	}
	switch status {
	case statusOK:
		if op != opLookup {
			acknowledge(conn)
			return nil, nil
		}
		value := make([]byte, n)
		if _, err := io.ReadFull(conn, value); err != nil {
			clear(value)
			return nil, err
		}
		acknowledge(conn)
		return value, nil
	case statusMiss:
		if op == opLookup {
			acknowledge(conn)
			return nil, ErrMiss
		}
	case statusClosing:
		acknowledge(conn)
		return nil, errClosing
	}
	return nil, errProto
}

func handle(conn io.ReadWriter, c *cache) {
	var request [requestSize]byte
	if _, err := io.ReadFull(conn, request[:]); err != nil {
		return
	}
	op := request[4]
	n := binary.BigEndian.Uint32(request[requestSize-4:])
	if string(request[:4]) != magic || n > maxPassphrase ||
		(op != opStore && (n != 0 || (op != opLookup && op != opInvalidate))) {
		respondAndWait(conn, statusBad, nil)
		return
	}
	var key cacheKey
	copy(key[:], request[5:])
	var payload []byte
	if op == opStore {
		payload = make([]byte, n)
		if _, err := io.ReadFull(conn, payload); err != nil {
			clear(payload)
			return
		}
	}
	out, status := c.apply(op, key, payload)
	if status != statusOK {
		clear(payload)
	}
	respondAndWait(conn, status, out)
}

func respondAndWait(conn io.ReadWriter, status byte, payload []byte) {
	err := respond(conn, status, payload)
	clear(payload)
	if err != nil {
		return
	}
	// Wait for the client's read (or close) under the original deadline.
	// Closing a Windows pipe immediately can race delivery of buffered bytes;
	// FlushFileBuffers, unlike this read, has no bounded I/O deadline.
	var ack [1]byte
	_, _ = io.ReadFull(conn, ack[:])
}

func acknowledge(w io.Writer) { _ = writeAll(w, []byte{0}) }

func respond(w io.Writer, status byte, payload []byte) error {
	var response [responseSize]byte
	copy(response[:], magic)
	response[4] = status
	binary.BigEndian.PutUint32(response[5:], uint32(len(payload)))
	if err := writeAll(w, response[:]); err != nil {
		return err
	}
	return writeAll(w, payload)
}

func writeAll(w io.Writer, b []byte) error {
	for len(b) != 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(b) {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
