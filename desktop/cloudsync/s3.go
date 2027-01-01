package cloudsync

import (
	"context"
	"errors"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type s3API interface {
	HeadBucket(context.Context, *s3.HeadBucketInput, ...func(*s3.Options)) (*s3.HeadBucketOutput, error)
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	ListObjectsV2(context.Context, *s3.ListObjectsV2Input, ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
}

type S3ObjectStore struct {
	client s3API
}

func NewS3ObjectStore(ctx context.Context, region, profile string) (*S3ObjectStore, error) {
	return NewS3ObjectStoreWithEndpoint(ctx, region, profile, "")
}

func NewS3ObjectStoreWithEndpoint(ctx context.Context, region, profile, endpoint string) (*S3ObjectStore, error) {
	options := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(region)}
	if profile != "" {
		options = append(options, awsconfig.WithSharedConfigProfile(profile))
	}
	configuration, err := awsconfig.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return nil, err
	}
	clientOptions := []func(*s3.Options){}
	if endpoint != "" {
		clientOptions = append(clientOptions, func(options *s3.Options) {
			options.BaseEndpoint = aws.String(endpoint)
			options.UsePathStyle = true
		})
	}
	return &S3ObjectStore{client: s3.NewFromConfig(configuration, clientOptions...)}, nil
}

func NewS3ObjectStoreWithClient(client s3API) *S3ObjectStore {
	return &S3ObjectStore{client: client}
}

func (store *S3ObjectStore) HeadBucket(ctx context.Context, bucket string) error {
	_, err := store.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &bucket})
	return err
}

func (store *S3ObjectStore) GetObject(ctx context.Context, bucket, key string) (Object, error) {
	result, err := store.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &bucket, Key: &key})
	if err != nil {
		var apiError interface{ ErrorCode() string }
		if errors.As(err, &apiError) && (apiError.ErrorCode() == "NoSuchKey" || apiError.ErrorCode() == "NotFound") {
			return Object{}, ErrObjectNotFound
		}
		return Object{}, err
	}
	object := Object{Body: result.Body}
	if result.ETag != nil {
		object.ETag = *result.ETag
	}
	if result.ContentLength != nil {
		object.Size = *result.ContentLength
	}
	return object, nil
}

func (store *S3ObjectStore) PutObject(ctx context.Context, bucket, key string, body io.Reader, size int64, contentType, ifMatch, ifNoneMatch string) (string, error) {
	input := &s3.PutObjectInput{Bucket: &bucket, Key: &key, Body: body, ContentLength: &size}
	if contentType != "" {
		input.ContentType = &contentType
	}
	if ifMatch != "" {
		input.IfMatch = &ifMatch
	}
	if ifNoneMatch != "" {
		input.IfNoneMatch = &ifNoneMatch
	}
	result, err := store.client.PutObject(ctx, input)
	if err != nil {
		return "", err
	}
	if result.ETag == nil {
		return "", nil
	}
	return *result.ETag, nil
}

func (store *S3ObjectStore) List(ctx context.Context, bucket, prefix string, visit func(string) error) error {
	var token *string
	for {
		result, err := store.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket: &bucket, Prefix: &prefix, ContinuationToken: token,
		})
		if err != nil {
			return err
		}
		for _, object := range result.Contents {
			if object.Key == nil {
				continue
			}
			if err := visit(*object.Key); err != nil {
				return err
			}
		}
		if result.NextContinuationToken == nil {
			return nil
		}
		token = result.NextContinuationToken
	}
}
