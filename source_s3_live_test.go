package main

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestS3Live(t *testing.T) {
	endpoint := os.Getenv("NIGHTAGENT_S3_LIVE_ENDPOINT")
	if endpoint == "" {
		t.Skip("NIGHTAGENT_S3_LIVE_ENDPOINT is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	options := s3ClientOptions{
		Endpoint: endpoint, Region: "us-east-1", Bucket: os.Getenv("NIGHTAGENT_S3_LIVE_BUCKET"), Addressing: "path",
		Credentials: s3Credentials{AccessKeyID: os.Getenv("NIGHTAGENT_S3_LIVE_ACCESS_KEY"), SecretAccessKey: os.Getenv("NIGHTAGENT_S3_LIVE_SECRET_KEY")},
	}
	client, err := newS3Client(options)
	must(t, err)
	response, err := client.do(ctx, http.MethodPut, "", nil, nil, nil, false, false)
	if err != nil && s3Status(err) != http.StatusConflict {
		t.Fatalf("create bucket: %v", err)
	}
	if response != nil {
		_ = response.Body.Close()
	}
	prefix := "nightagent-live/"
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanupCancel()
		objects, listErr := client.List(cleanupCtx, prefix, "")
		if listErr != nil {
			t.Errorf("list live cleanup: %v", listErr)
			return
		}
		for _, object := range objects {
			if deleteErr := client.Delete(cleanupCtx, object.Key, ""); deleteErr != nil {
				t.Errorf("delete live object %s: %v", object.Key, deleteErr)
			}
		}
	}()

	s := quietSettings(t, nil)
	config := sourceConfig{
		ID: "live", Kind: "s3", Enabled: true, ScheduleByName: true, Snapshot: "move", Timeout: 30 * time.Second,
		Fields: map[string]any{
			"endpoint": endpoint, "region": "us-east-1", "bucket": options.Bucket, "addressing": "path",
			"prefix": prefix, "inbox": "inbox/", "outputs": "outputs/", "access_key_id": options.Credentials.AccessKeyID,
			"secret_access_key": options.Credentials.SecretAccessKey, "session_token": "", "ca_file": "", "refresh_interval": time.Minute,
		},
	}
	opened, err := openS3Source(config, sourceEnv{Settings: s, StateDir: t.TempDir()})
	must(t, err)
	runSourceContract(t, opened)

	config.Fields["prefix"] = prefix + "steps/" // Below the prefix that is cleaned up.
	runS3Steps(t, ctx, func() *s3Source {
		opened, err := openS3Source(config, sourceEnv{Settings: s, StateDir: t.TempDir()})
		must(t, err)
		return opened.(*s3Source)
	})
}
