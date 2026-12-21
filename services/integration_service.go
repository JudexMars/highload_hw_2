package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/JudexMars/highload_hw_2/models"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const bucket = "notifications"

var ErrNotificationNotFound = errors.New("notification not found")

type Mailbox struct {
	client *minio.Client
}

func NewMailbox(ctx context.Context, endpoint, key, secret string) (*Mailbox, error) {
	if key == "" || secret == "" {
		return nil, errors.New("missing MinIO credentials")
	}
	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(key, secret, ""),
		Secure: false, // local Docker network only
	})
	if err != nil {
		return nil, err
	}
	exists, err := client.BucketExists(ctx, bucket)
	if err != nil {
		return nil, err
	}
	if !exists {
		if err := client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
			return nil, fmt.Errorf("create mailbox: %w", err)
		}
	}
	return &Mailbox{client}, nil
}

func (m *Mailbox) Send(ctx context.Context, event models.Notification) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = m.client.PutObject(ctx, bucket, event.ID+".json", bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: "application/json"})
	return err
}

func (m *Mailbox) Read(ctx context.Context, id string) (models.Notification, error) {
	var event models.Notification
	obj, err := m.client.GetObject(ctx, bucket, id+".json", minio.GetObjectOptions{})
	if err != nil {
		return event, err
	}
	defer obj.Close()
	data, err := io.ReadAll(io.LimitReader(obj, 4096))
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return event, ErrNotificationNotFound
		}
		return event, err
	}
	err = json.Unmarshal(data, &event)
	return event, err
}
