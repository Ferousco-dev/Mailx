// Package storage contains MailX's local persistence foundation.
package storage

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Ferousco-dev/mailx/internal/mail"
)

// ErrRecordExists means Save was called twice for the same record ID AND
// the existing record is verified complete (Save checks this — see its
// doc): the message directory exists AND loads cleanly. Callers with their
// own idempotent-retry semantics (e.g. "does a durable record for this ID
// already exist elsewhere") should treat this as confirmation the earlier
// write succeeded, not as a failure to retry (PR review: a caller that
// blindly retried on ANY Save error could loop forever on this specific
// one, since it never stops recurring for the same ID). Save never returns
// this for a crash-partial (incomplete) directory — it silently repairs
// that case instead (PR review, second finding: a caller trusting
// ErrRecordExists as "success" must never be handed it for content that
// cannot actually be loaded later).
var ErrRecordExists = errors.New("record already exists")

const (
	// DefaultRoot is the portable development location for MailX data.
	DefaultRoot    = "data"
	messagesDir    = "messages"
	messageFile    = "message.eml"
	metadataFile   = "metadata.json"
	attachmentsDir = "attachments"
)

// MessageRecord gives a parsed message a MailX-owned local identity. ID is
// separate from Message.MessageID, which is untrusted email metadata.
type MessageRecord struct {
	ID         string
	ReceivedAt time.Time
	Envelope   mail.Envelope
	Message    mail.Message
}

// StoredMessage is a message read from MailX's local persistence layout. Raw
// contains the exact bytes from message.eml. Attachments are represented by
// metadata only so loading a message does not also load potentially large
// attachment files into memory.
type StoredMessage struct {
	Metadata StoredMessageMetadata
	Raw      []byte
}

// StoredMessageMetadata is the derived, indexable metadata saved alongside a
// message's raw email.
type StoredMessageMetadata struct {
	ID          string             `json:"id"`
	ReceivedAt  time.Time          `json:"received_at"`
	Envelope    StoredEnvelope     `json:"envelope"`
	Message     StoredHeaders      `json:"message"`
	MIME        StoredMIME         `json:"mime"`
	Attachments []StoredAttachment `json:"attachments"`
}

// StoredEnvelope is the SMTP envelope recorded when MailX received a message.
type StoredEnvelope struct {
	MailFrom string   `json:"mail_from"`
	RcptTo   []string `json:"rcpt_to"`
}

// StoredHeaders contains parsed Internet-message headers saved as metadata.
type StoredHeaders struct {
	From      string   `json:"from"`
	To        []string `json:"to"`
	Cc        []string `json:"cc"`
	Bcc       []string `json:"bcc"`
	Subject   string   `json:"subject"`
	Date      string   `json:"date"`
	MessageID string   `json:"message_id"`
}

// StoredMIME contains parsed MIME metadata saved with a message.
type StoredMIME struct {
	Version                 string `json:"version"`
	ContentType             string `json:"content_type"`
	MediaType               string `json:"media_type"`
	Charset                 string `json:"charset"`
	ContentTransferEncoding string `json:"content_transfer_encoding"`
	ContentDisposition      string `json:"content_disposition"`
}

// StoredAttachment describes an attachment file controlled by MailX.
type StoredAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	StoredName  string `json:"stored_name"`
}

// NewMessageRecord creates a locally identifiable record for a parsed email.
func NewMessageRecord(envelope mail.Envelope, message mail.Message) (MessageRecord, error) {
	id, err := NewID()
	if err != nil {
		return MessageRecord{}, err
	}
	return MessageRecord{
		ID:         id,
		ReceivedAt: time.Now().UTC(),
		Envelope:   envelope,
		Message:    message,
	}, nil
}

// NewID returns a path-safe, locally generated MailX message identifier.
func NewID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate MailX message ID: %w", err)
	}
	return hex.EncodeToString(bytes), nil
}

// FileStore describes MailX's local filesystem layout.
type FileStore struct {
	root            string
	writeAttachment func(string, []byte) error
}

// NewFileStore creates a store rooted at root and initializes its messages
// directory. An empty root uses the portable development default, ./data.
func NewFileStore(root string) (*FileStore, error) {
	if root == "" {
		root = DefaultRoot
	}
	store := &FileStore{root: root, writeAttachment: writeBytesExclusive}
	if err := store.Initialize(); err != nil {
		return nil, err
	}
	return store, nil
}

// Root returns the configured storage root.
func (s *FileStore) Root() string {
	return s.root
}

// MessagesDir returns the future home of per-message storage directories.
func (s *FileStore) MessagesDir() string {
	return filepath.Join(s.root, messagesDir)
}

// Initialize safely creates the storage root and messages directory. It does
// not create message directories or write message data.
func (s *FileStore) Initialize() error {
	if err := os.MkdirAll(s.MessagesDir(), 0o700); err != nil {
		return fmt.Errorf("initialize MailX storage at %q: %w", s.MessagesDir(), err)
	}
	return nil
}

// repairGracePeriod is retained for compatibility with legacy crash tests.
const repairGracePeriod = 5 * time.Second

// Save persists a record's exact raw message and its derived metadata
// atomically by writing to a sibling temporary directory, syncing, and
// renaming into place. A record ID may be saved only once; concurrent racers
// never observe an incomplete directory or delete a committed record.
func (s *FileStore) Save(record MessageRecord) error {
	if err := validateID(record.ID); err != nil {
		return err
	}
	if record.Message.Raw == "" {
		return fmt.Errorf("save message %q: raw message is empty", record.ID)
	}
	if record.ReceivedAt.IsZero() {
		return fmt.Errorf("save message %q: received timestamp is empty", record.ID)
	}
	if err := s.Initialize(); err != nil {
		return err
	}

	messageDir := filepath.Join(s.MessagesDir(), record.ID)
	// Fast check: if a complete record already exists, skip temp writes.
	if _, err := os.Stat(messageDir); err == nil {
		if _, loadErr := s.Load(record.ID); loadErr == nil {
			return fmt.Errorf("save message %q: %w", record.ID, ErrRecordExists)
		}
	}

	tmpDir, err := os.MkdirTemp(s.MessagesDir(), ".tmp-"+record.ID+"-*")
	if err != nil {
		return fmt.Errorf("create temp message directory for %q: %w", record.ID, err)
	}
	committed := false
	defer func() {
		if !committed {
			s.cleanupFailedSave(tmpDir)
		}
	}()
	if err := os.Chmod(tmpDir, 0o700); err != nil {
		return fmt.Errorf("chmod temp message directory %q: %w", tmpDir, err)
	}

	rawPath := filepath.Join(tmpDir, messageFile)
	if err := writeStringExclusive(rawPath, record.Message.Raw); err != nil {
		return fmt.Errorf("write raw message %q: %w", rawPath, err)
	}

	if len(record.Message.Attachments) > 0 {
		attachmentDirectory := filepath.Join(tmpDir, attachmentsDir)
		if err := os.Mkdir(attachmentDirectory, 0o700); err != nil {
			return fmt.Errorf("create attachments directory %q: %w", attachmentDirectory, err)
		}
		for index, attachment := range record.Message.Attachments {
			path := filepath.Join(attachmentDirectory, storedAttachmentName(index))
			if err := s.writeAttachmentFile(path, attachment.Content); err != nil {
				return fmt.Errorf("write attachment %q: %w", path, err)
			}
		}
	}

	metadata, err := json.MarshalIndent(newMetadata(record), "", "  ")
	if err != nil {
		return fmt.Errorf("marshal metadata for message %q: %w", record.ID, err)
	}
	metadataPath := filepath.Join(tmpDir, metadataFile)
	if err := writeBytesExclusive(metadataPath, metadata); err != nil {
		return fmt.Errorf("write metadata %q: %w", metadataPath, err)
	}
	syncDir(tmpDir)

	if err := os.Rename(tmpDir, messageDir); err != nil {
		// Another writer may have committed first, or a legacy partial
		// directory may occupy messageDir. Never remove a valid record.
		if _, statErr := os.Stat(messageDir); statErr == nil {
			if _, loadErr := s.Load(record.ID); loadErr == nil {
				return fmt.Errorf("save message %q: %w", record.ID, ErrRecordExists)
			}
			// Legacy incomplete non-empty dir: remove and retry rename once.
			if rmErr := os.RemoveAll(messageDir); rmErr == nil {
				if retryErr := os.Rename(tmpDir, messageDir); retryErr == nil {
					syncDir(s.MessagesDir())
					committed = true
					return nil
				}
				if _, loadErr := s.Load(record.ID); loadErr == nil {
					return fmt.Errorf("save message %q: %w", record.ID, ErrRecordExists)
				}
			}
		}
		return fmt.Errorf("commit message directory %q: %w", messageDir, err)
	}
	syncDir(s.MessagesDir())
	committed = true
	return nil
}

func syncDir(path string) {
	if d, err := os.Open(path); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// Delete removes id's entire message directory (raw .eml, metadata,
// attachments). Used by v0.46's retention purge after the database has
// already deleted the corresponding messages row. A missing directory is
// not an error - deleting something already gone is the desired end state,
// not a failure (e.g. a retry after a partial prior purge).
func (s *FileStore) Delete(id string) error {
	if err := validateID(id); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(s.MessagesDir(), id)); err != nil {
		return fmt.Errorf("delete message %q: %w", id, err)
	}
	return nil
}

// Load reads one persisted message by its MailX-owned ID. The raw message is
// read from message.eml; all other returned information comes from
// metadata.json.
func (s *FileStore) Load(id string) (StoredMessage, error) {
	if err := validateID(id); err != nil {
		return StoredMessage{}, err
	}
	metadata, err := s.loadMetadata(id)
	if err != nil {
		return StoredMessage{}, err
	}
	rawPath := filepath.Join(s.MessagesDir(), id, messageFile)
	raw, err := readRegularFile(rawPath)
	if err != nil {
		return StoredMessage{}, fmt.Errorf("read raw message %q: %w", rawPath, err)
	}
	return StoredMessage{Metadata: metadata, Raw: raw}, nil
}

// List returns metadata for every persisted message. Entries are ordered by
// their MailX IDs, matching os.ReadDir's lexical directory order.
func (s *FileStore) List() ([]StoredMessageMetadata, error) {
	entries, err := os.ReadDir(s.MessagesDir())
	if err != nil {
		return nil, fmt.Errorf("list messages in %q: %w", s.MessagesDir(), err)
	}
	messages := make([]StoredMessageMetadata, 0, len(entries))
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("list messages: message directory %q is a symlink", entry.Name())
		}
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		if err := validateID(id); err != nil {
			// Unrelated directories (OS artifacts, admin scratch space,
			// etc.) must not break listing of valid messages. Valid-ID
			// directories with corrupt content still fail closed below via
			// loadMetadata.
			continue
		}
		metadata, err := s.loadMetadata(id)
		if err != nil {
			return nil, err
		}
		messages = append(messages, metadata)
	}
	return messages, nil
}

func (s *FileStore) loadMetadata(id string) (StoredMessageMetadata, error) {
	messageDirectory := filepath.Join(s.MessagesDir(), id)
	if err := validateMessageDirectory(messageDirectory); err != nil {
		return StoredMessageMetadata{}, err
	}
	metadataPath := filepath.Join(s.MessagesDir(), id, metadataFile)
	encoded, err := readRegularFile(metadataPath)
	if err != nil {
		return StoredMessageMetadata{}, fmt.Errorf("read metadata %q: %w", metadataPath, err)
	}
	var metadata StoredMessageMetadata
	if err := json.Unmarshal(encoded, &metadata); err != nil {
		return StoredMessageMetadata{}, fmt.Errorf("decode metadata %q: %w", metadataPath, err)
	}
	if err := validateMetadata(id, metadata); err != nil {
		return StoredMessageMetadata{}, fmt.Errorf("validate metadata %q: %w", metadataPath, err)
	}
	return metadata, nil
}

func validateMessageDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect message directory %q: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("message directory %q is not a directory", path)
	}
	return nil
}

func readRegularFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("path is not a regular file")
	}
	return os.ReadFile(path)
}

func writeStringExclusive(path, content string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	// A single Write may write fewer bytes than requested, so loop until
	// the full content is persisted instead of failing the save on a
	// benign short write.
	remaining := content
	for len(remaining) > 0 {
		written, writeErr := io.WriteString(file, remaining)
		if writeErr != nil {
			_ = file.Close()
			return writeErr
		}
		if written == 0 {
			_ = file.Close()
			return io.ErrShortWrite
		}
		remaining = remaining[written:]
	}
	if err := file.Close(); err != nil {
		return err
	}
	return nil
}

func writeBytesExclusive(path string, content []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	remaining := content
	for len(remaining) > 0 {
		written, writeErr := file.Write(remaining)
		if writeErr != nil {
			_ = file.Close()
			return writeErr
		}
		if written == 0 {
			_ = file.Close()
			return io.ErrShortWrite
		}
		remaining = remaining[written:]
	}
	if err := file.Close(); err != nil {
		return err
	}
	return nil
}

func (s *FileStore) writeAttachmentFile(path string, content []byte) error {
	if s.writeAttachment == nil {
		return writeBytesExclusive(path, content)
	}
	return s.writeAttachment(path, content)
}

func (s *FileStore) cleanupFailedSave(messageDir string) {
	_ = os.RemoveAll(messageDir)
}

func newMetadata(record MessageRecord) StoredMessageMetadata {
	metadata := StoredMessageMetadata{
		ID:         record.ID,
		ReceivedAt: record.ReceivedAt,
		Envelope: StoredEnvelope{
			MailFrom: record.Envelope.MailFrom,
			RcptTo:   record.Envelope.Recipients,
		},
		Message: StoredHeaders{
			From:      record.Message.From,
			To:        record.Message.To,
			Cc:        record.Message.Cc,
			Bcc:       record.Message.Bcc,
			Subject:   record.Message.Subject,
			Date:      record.Message.Date,
			MessageID: record.Message.MessageID,
		},
		MIME: StoredMIME{
			Version:                 record.Message.MIMEVersion,
			ContentType:             record.Message.ContentType,
			MediaType:               record.Message.MediaType,
			Charset:                 record.Message.Charset,
			ContentTransferEncoding: record.Message.ContentTransferEncoding,
			ContentDisposition:      record.Message.ContentDisposition,
		},
		Attachments: make([]StoredAttachment, 0, len(record.Message.Attachments)),
	}
	for index, attachment := range record.Message.Attachments {
		metadata.Attachments = append(metadata.Attachments, StoredAttachment{
			Filename:    attachment.Filename,
			ContentType: attachment.ContentType,
			Size:        len(attachment.Content),
			StoredName:  storedAttachmentName(index),
		})
	}
	return metadata
}

func storedAttachmentName(index int) string {
	return fmt.Sprintf("%04d.bin", index+1)
}

func validateMetadata(id string, metadata StoredMessageMetadata) error {
	if err := validateID(metadata.ID); err != nil {
		return fmt.Errorf("metadata ID: %w", err)
	}
	if metadata.ID != id {
		return fmt.Errorf("metadata ID %q does not match requested ID %q", metadata.ID, id)
	}
	if metadata.ReceivedAt.IsZero() {
		return fmt.Errorf("received timestamp is empty")
	}
	for index, attachment := range metadata.Attachments {
		if attachment.Size < 0 {
			return fmt.Errorf("attachment %d has a negative size", index+1)
		}
		if attachment.StoredName != storedAttachmentName(index) {
			return fmt.Errorf("attachment %d has invalid stored name %q", index+1, attachment.StoredName)
		}
	}
	return nil
}

func validateID(id string) error {
	if len(id) != 32 {
		return fmt.Errorf("invalid MailX message ID %q", id)
	}
	for _, character := range id {
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return fmt.Errorf("invalid MailX message ID %q", id)
		}
	}
	return nil
}
