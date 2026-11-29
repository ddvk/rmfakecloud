package messages

import (
	"encoding/json"
	"time"

	"github.com/ddvk/rmfakecloud/internal/common"
)

// NotificationType type of the notifiction
type NotificationType string

const (
	//DocAddedEvent addded
	DocAddedEvent NotificationType = "DocAdded"
	//DocDeletedEvent deleted
	DocDeletedEvent NotificationType = "DocDeleted"

	//SyncCompletedEvent sync completed sync15
	SyncCompletedEvent NotificationType = "SyncComplete"

	PasscodeResetApprovedEvent NotificationType = "PasscodeResetApproved"

	ScreenshareMessageEvent NotificationType = "ScreenshareMessage"

	// ScreenshareRoomCreatedEvent tells the desktop apps that a device opened a screen share room
	ScreenshareRoomCreatedEvent NotificationType = "ScreenshareRoomCreated"
)

// BlobStorageRequest else
type BlobStorageRequest struct {
	Method       string `json:"http_method"`
	Initial      bool   `json:"initial_sync"`
	RelativePath string `json:"relative_path"`
}

// BlobStorageResponse  what else
type BlobStorageResponse struct {
	Expires        string `json:"expires"`
	Method         string `json:"method"`
	RelativePath   string `json:"relative_path"`
	URL            string `json:"url"`
	MaxRequestSize int64  `json:"maxuploadsize_bytes,omitempty"`
}

// StatusResponse what else
type StatusResponse struct {
	ID      string `json:"ID"`
	Message string `json:"Message"`
	Success bool   `json:"Success"`
	Version int    `json:"Version"`
}

// WsMessage websocket notification
type WsMessage struct {
	Message      NotificationMessage `json:"message"`
	Subscription string              `json:"subscription,omitempty"`
}

// NotificationMessage child object
type NotificationMessage struct {
	Attributes   Attributes `json:"attributes"`
	Data         string     `json:"data,omitempty"`
	MessageID    string     `json:"messageId,omitempty"`
	MessageID2   string     `json:"message_id,omitempty"`
	MessageID3   string     `json:"messageid,omitempty"`
	PublishTime  string     `json:"publishTime,omitempty"`
	PublishTime2 string     `json:"publish_time,omitempty"`
}

// Attributes child object
type Attributes struct {
	Auth0UserID      string           `json:"auth0UserID"`
	Bookmarked       bool             `json:"bookmarked,omitempty"`
	DeviceID         string           `json:"deviceID,omitempty"`
	DeviceName       string           `json:"deviceName,omitempty"`
	Event            NotificationType `json:"event"`
	ID               string           `json:"id,omitempty"`
	Parent           string           `json:"parent,omitempty"`
	SourceDeviceDesc string           `json:"sourceDeviceDesc"`
	SourceDeviceID   string           `json:"sourceDeviceID"`
	Type             common.EntryType `json:"type,omitempty"`
	Version          string           `json:"version,omitempty"`
	VissibleName     string           `json:"vissibleName,omitempty"`
}

// RawMetadata just a raw document, used by the legacy api
type RawMetadata struct {
	ID                string           `json:"ID"`
	Version           int              `json:"Version"`
	Message           string           `json:"Message"`
	Success           bool             `json:"Success"`
	BlobURLGet        string           `json:"BlobURLGet"`
	BlobURLGetExpires string           `json:"BlobURLGetExpires"`
	ModifiedClient    string           `json:"ModifiedClient"`
	Type              common.EntryType `json:"Type"`
	VissibleName      string           `json:"VissibleName"`
	CurrentPage       int              `json:"CurrentPage"`
	Bookmarked        bool             `json:"Bookmarked"`
	Parent            string           `json:"Parent"`
}

// IDRequest request with only an id
type IDRequest struct {
	ID string `json:"ID"`
}

// UploadRequest upload reuquest
type UploadRequest struct {
	ID      string `json:"ID"`
	Parent  string `json:"Parent"`
	Type    string `json:"Type"`
	Version int    `json:"Version"`
}

// UploadResponse surprise
type UploadResponse struct {
	ID                string `json:"ID"`
	Message           string `json:"Mesasge"`
	Success           bool   `json:"Success"`
	BlobURLPut        string `json:"BlobURLPut"`
	BlobURLPutExpires string `json:"BlobURLPutExpires"`
	Version           int    `json:"Version"`
}

// EndpointReponse endpoint hosts
type EndpointsResponse struct {
	Notifications string `json:"notifications"`
	Webapp        string `json:"webapp"`
	MQTT          string `json:"mqttbroker,omitempty"`
}

// HostResponse what the host responded
type HostResponse struct {
	Host   string `json:"Host"`
	Status string `json:"Status"`
}

// PasscodeReset is the tablet-facing representation of a passcode reset request.
type PasscodeReset struct {
	DeviceID   string    `json:"DeviceID"`
	DeviceName string    `json:"DeviceName"`
	RequestID  string    `json:"RequestID"`
	Created    time.Time `json:"Created"`
	Expires    time.Time `json:"Expires"`
	Approved   bool      `json:"Approved"`
}

// DeviceTokenRequest give me token
type DeviceTokenRequest struct {
	Code       string `json:"code"`
	DeviceDesc string `json:"deviceDesc"`
	DeviceID   string `json:"deviceID"`
}

// SyncCompleted sync ended
type SyncCompleted struct {
	ID         string `json:"id"`
	Generation int64  `json:"generation"`
}

// SyncCompleted sync ended
type SyncCompletedRequestV2 struct {
	Generation int64 `json:"generation"`
}

// SyncRootV3Request
type SyncRootV3Request struct {
	Generation int64  `json:"generation"`
	Hash       string `json:"hash,omitempty"`
	Broadcast  bool   `json:"broadcast"`
}

// SyncRootV3Response
type SyncRootV3Response struct {
	Generation int64  `json:"generation"`
	Hash       string `json:"hash,omitempty"`
}

// SyncRootV4Response
type SyncRootV4Response struct {
	Generation    int64  `json:"generation"`
	Hash          string `json:"hash,omitempty"`
	SchemaVersion int64  `json:"schemaVersion"`
}

type CheckFiles struct {
	Filename string   `json:"filename"`
	Files    []string `json:"files"`
	Reason   string   `json:"reason"`
}

type MissingFiles struct {
	MissingFiles []string `json:"missingFiles"`
}

type MissingHashes struct {
	Hashes []string `json:"hashes"`
}

// IntegrationsResponse integrations
type IntegrationsResponse struct {
	Integrations []Integration `json:"integrations"`
}

// Integration integrations (google,dropbox)
type Integration struct {
	Added        time.Time `json:"added"`
	ID           string    `json:"id"`
	Issues       string    `json:"issues"`
	Name         string    `json:"name"`
	Provider     string    `json:"provider"`
	ProviderType string    `json:"providerType"`
	UserID       string    `json:"userID"`
}

type IntegrationFile struct {
	DateChanged        time.Time `json:"dateChanged"`
	FileExtension      string    `json:"fileExtension"`
	FileID             string    `json:"fileID"`
	FileType           string    `json:"fileType"`
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	ProvidedFileType   string    `json:"providedFileType"`
	SupportedFileTypes []string  `json:"supportedFileTypes"`
	Size               int64     `json:"size"`
	SourceFileType     string    `json:"sourceFileType"`
}

func NewIntegrationFolder(id, name string) *IntegrationFolder {
	return &IntegrationFolder{
		FolderID:   id,
		ID:         id,
		Name:       name,
		Path:       "",
		Files:      []*IntegrationFile{},
		SubFolders: []*IntegrationFolder{},
	}
}

type IntegrationFolder struct {
	FolderID   string               `json:"folderID"`
	ID         string               `json:"id"`
	Name       string               `json:"name"`
	Path       string               `json:"path"`
	Files      []*IntegrationFile   `json:"files"`
	SubFolders []*IntegrationFolder `json:"subFolders"`
}

type IntegrationMetadata struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Thumbnail is base64 encoded string of an image/png
	Thumbnail        []byte `json:"thumbnail"`
	SourceFileType   string `json:"sourceFileType"`
	ProvidedFileType string `json:"providedFileType"`
	FileType         string `json:"fileType"`
}

type IntegrationMessageData struct {
	Destinations []json.RawMessage `json:"destinations"`
}
