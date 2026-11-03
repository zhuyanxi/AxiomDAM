package localstore

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrConflict        = errors.New("conflicting resource")
	ErrContentExists   = errors.New("content already belongs to another asset")
	ErrInvalidRelation = errors.New("relations require two different assets and a supported type")
	ErrRelationCycle   = errors.New("derived_from relations cannot form a cycle")
)

type Version struct {
	ID           string    `json:"id"`
	Number       int       `json:"number"`
	BlobRef      string    `json:"blob_ref"`
	SHA256       string    `json:"sha256"`
	Filename     string    `json:"filename"`
	MIMEType     string    `json:"mime_type"`
	Kind         string    `json:"kind"`
	Size         int64     `json:"size"`
	ThumbnailRef string    `json:"-"`
	HasThumbnail bool      `json:"has_thumbnail"`
	Width        int       `json:"width"`
	Height       int       `json:"height"`
	CreatedAt    time.Time `json:"created_at"`
}

type Collection struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type Asset struct {
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	Description    string            `json:"description"`
	Tags           []string          `json:"tags"`
	Fields         map[string]string `json:"fields"`
	Favorite       bool              `json:"favorite"`
	CurrentVersion Version           `json:"current_version"`
	Collections    []Collection      `json:"collections"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	DeletedAt      *time.Time        `json:"deleted_at"`
}

type Metadata struct {
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Tags        []string          `json:"tags"`
	Fields      map[string]string `json:"fields"`
	Favorite    bool              `json:"favorite"`
}

func (metadata *Metadata) Validate() error {
	metadata.Title = strings.TrimSpace(metadata.Title)
	if length := utf8.RuneCountInString(metadata.Title); length < 1 || length > 240 {
		return errors.New("title must contain 1 to 240 characters")
	}
	if utf8.RuneCountInString(metadata.Description) > 10000 {
		return errors.New("description exceeds 10000 characters")
	}
	if len(metadata.Tags) > 30 {
		return errors.New("at most 30 tags are allowed")
	}
	tags := make([]string, 0, len(metadata.Tags))
	for _, tag := range metadata.Tags {
		tag = strings.TrimSpace(tag)
		if length := utf8.RuneCountInString(tag); length < 1 || length > 64 {
			return errors.New("tags must contain 1 to 64 characters")
		}
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	metadata.Tags = tags
	if metadata.Fields == nil {
		metadata.Fields = map[string]string{}
	}
	if len(metadata.Fields) > 30 {
		return errors.New("at most 30 custom fields are allowed")
	}
	for key, value := range metadata.Fields {
		if strings.TrimSpace(key) == "" || utf8.RuneCountInString(key) > 64 || utf8.RuneCountInString(value) > 1000 {
			return fmt.Errorf("invalid custom field %q", key)
		}
	}
	return nil
}

type TagCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type FieldValueFacet struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type FieldFacet struct {
	Key    string            `json:"key"`
	Values []FieldValueFacet `json:"values"`
}

type Library struct {
	AssetCount    int            `json:"asset_count"`
	VersionCount  int            `json:"version_count"`
	FavoriteCount int            `json:"favorite_count"`
	TrashCount    int            `json:"trash_count"`
	SharedCount   int            `json:"shared_count"`
	OriginalBytes int64          `json:"original_bytes"`
	Kinds         map[string]int `json:"kinds"`
	Tags          []TagCount     `json:"tags"`
	FieldFacets   []FieldFacet   `json:"field_facets"`
	Collections   []Collection   `json:"collections"`
}

type Page struct {
	Items  []Asset `json:"items"`
	Total  int     `json:"total"`
	Limit  int     `json:"limit"`
	Offset int     `json:"offset"`
}

type Filter struct {
	Query      string
	Tag        string
	Fields     map[string]string
	Kind       string
	Collection string
	Favorite   bool
	Trash      bool
	Shared     bool
	After      *time.Time
	Before     *time.Time
	Sort       string
	Limit      int
	Offset     int
}

type IngestInput struct {
	BlobRef      string
	SHA256       string
	Size         int64
	Filename     string
	MIMEType     string
	Kind         string
	ThumbnailRef string
	Width        int
	Height       int
	VersionOf    string
	CollectionID string
}

type Relation struct {
	ID            string    `json:"id"`
	SourceID      string    `json:"source_id"`
	TargetID      string    `json:"target_id"`
	Kind          string    `json:"kind"`
	SourceTitle   string    `json:"source_title"`
	TargetTitle   string    `json:"target_title"`
	SourceDeleted bool      `json:"source_deleted"`
	TargetDeleted bool      `json:"target_deleted"`
	CreatedAt     time.Time `json:"created_at"`
}

type Share struct {
	ID            string     `json:"id"`
	VersionID     string     `json:"version_id"`
	VersionNumber int        `json:"version_number"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     time.Time  `json:"expires_at"`
	RevokedAt     *time.Time `json:"revoked_at"`
}

type PublicShare struct {
	Title     string    `json:"title"`
	Version   Version   `json:"version"`
	ExpiresAt time.Time `json:"expires_at"`
}
