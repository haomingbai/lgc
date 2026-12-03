package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
)

const (
	// snapshotVersion is the only envelope schema version this build accepts.
	snapshotVersion = 1
	// maxSnapshotBytes bounds one opaque session envelope.
	maxSnapshotBytes = 1 << 20
	// maxCookieRecords bounds the number of cookies in one envelope.
	maxCookieRecords = 512
)

var (
	errSnapshotTooLarge    = errors.New("session snapshot exceeds size limit")
	errSnapshotCorrupt     = errors.New("session snapshot is corrupt")
	errSnapshotVersion     = errors.New("unsupported session snapshot version")
	errSnapshotTrailing    = errors.New("session snapshot has trailing data")
	errSnapshotCookieLimit = errors.New("session snapshot contains too many cookies")
)

type snapshotUser struct {
	Account string `json:"account"`
	Locked  bool   `json:"locked"`
}

type snapshotSession struct {
	Cookies   []cookieRecord `json:"cookies,omitempty"`
	CSRF      string         `json:"csrf,omitempty"`
	SyncToken string         `json:"syncToken,omitempty"`
}

type snapshotEnvelope struct {
	Version int              `json:"version"`
	User    *snapshotUser    `json:"user,omitempty"`
	Session *snapshotSession `json:"session,omitempty"`
}

// EncodeSessionSnapshot produces the versioned opaque envelope owned by this
// module.
func EncodeSessionSnapshot(snapshot SessionSnapshot) ([]byte, error) {
	version := snapshot.version
	if version == 0 {
		version = snapshotVersion
	}
	if version != snapshotVersion {
		return nil, domain.Wrap(
			domain.ErrUnauthenticated,
			"encode session snapshot",
			fmt.Errorf("%w: %d", errSnapshotVersion, version),
		)
	}

	envelope := snapshotEnvelope{Version: version}
	if snapshot.user != nil {
		envelope.User = &snapshotUser{
			Account: snapshot.user.Account,
			Locked:  snapshot.user.Locked,
		}
	}
	if snapshot.session != nil {
		cookies, err := decodeCookieRecords(snapshot.session.cookies)
		if err != nil {
			return nil, domain.Wrap(domain.ErrUnauthenticated, "encode session snapshot", err)
		}
		if err := validateCookieRecords(cookies); err != nil {
			return nil, domain.Wrap(domain.ErrUnauthenticated, "encode session snapshot", err)
		}
		envelope.Session = &snapshotSession{
			Cookies:   cookies,
			CSRF:      snapshot.session.csrfToken,
			SyncToken: snapshot.session.syncToken,
		}
	}

	encoded, err := json.Marshal(envelope)
	if err != nil {
		return nil, domain.Wrap(domain.ErrUnauthenticated, "encode session snapshot", err)
	}
	if len(encoded) > maxSnapshotBytes {
		return nil, domain.Wrap(domain.ErrUnauthenticated, "encode session snapshot", errSnapshotTooLarge)
	}
	return encoded, nil
}

// DecodeSessionSnapshot validates and restores the versioned opaque envelope.
func DecodeSessionSnapshot(envelope []byte) (SessionSnapshot, error) {
	if len(envelope) == 0 {
		return SessionSnapshot{}, domain.Wrap(
			domain.ErrUnauthenticated,
			"decode session snapshot",
			errSnapshotCorrupt,
		)
	}
	if len(envelope) > maxSnapshotBytes {
		return SessionSnapshot{}, domain.Wrap(
			domain.ErrUnauthenticated,
			"decode session snapshot",
			errSnapshotTooLarge,
		)
	}

	var decoded snapshotEnvelope
	if err := decodeStrictJSON(envelope, &decoded); err != nil {
		return SessionSnapshot{}, domain.Wrap(domain.ErrUnauthenticated, "decode session snapshot", err)
	}
	if decoded.Version != snapshotVersion {
		return SessionSnapshot{}, domain.Wrap(
			domain.ErrUnauthenticated,
			"decode session snapshot",
			fmt.Errorf("%w: %d", errSnapshotVersion, decoded.Version),
		)
	}

	snapshot := SessionSnapshot{version: snapshotVersion}
	if decoded.User != nil {
		snapshot.user = &UserInfo{
			Account: decoded.User.Account,
			Locked:  decoded.User.Locked,
		}
	}
	if decoded.Session != nil {
		if err := validateCookieRecords(decoded.Session.Cookies); err != nil {
			return SessionSnapshot{}, domain.Wrap(domain.ErrUnauthenticated, "decode session snapshot", err)
		}
		cookies, err := encodeCookieRecordsStrict(decoded.Session.Cookies)
		if err != nil {
			return SessionSnapshot{}, domain.Wrap(domain.ErrUnauthenticated, "decode session snapshot", err)
		}
		snapshot.session = &SessionInfo{
			cookies:   cookies,
			csrfToken: decoded.Session.CSRF,
			syncToken: decoded.Session.SyncToken,
		}
	}
	return snapshot, nil
}

// decodeCookieRecords parses the opaque cookie list stored in SessionInfo.
func decodeCookieRecords(data []byte) ([]cookieRecord, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var records []cookieRecord
	if err := decodeStrictJSON(data, &records); err != nil {
		return nil, err
	}
	return records, nil
}

// encodeCookieRecords serializes a jar snapshot for SessionInfo.
func encodeCookieRecords(records []cookieRecord) []byte {
	data, err := json.Marshal(records)
	if err != nil {
		return nil
	}
	return data
}

func encodeCookieRecordsStrict(records []cookieRecord) ([]byte, error) {
	if records == nil {
		return nil, nil
	}
	data, err := json.Marshal(records)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// validateCookieRecords rejects structurally unusable cookie records.
func validateCookieRecords(records []cookieRecord) error {
	if len(records) > maxCookieRecords {
		return errSnapshotCookieLimit
	}
	for _, record := range records {
		if !validCookieName(record.Name) {
			return fmt.Errorf("%w: invalid cookie name", errSnapshotCorrupt)
		}
		if record.Domain == "" || strings.ContainsAny(record.Domain, " \t\r\n/\\") {
			return fmt.Errorf("%w: invalid cookie domain", errSnapshotCorrupt)
		}
		if record.Path != "" && !strings.HasPrefix(record.Path, "/") {
			return fmt.Errorf("%w: invalid cookie path", errSnapshotCorrupt)
		}
	}
	return nil
}

// decodeStrictJSON decodes exactly one JSON value and rejects unknown fields
// and trailing content.
func decodeStrictJSON(data []byte, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return errSnapshotTrailing
	}
	return nil
}
