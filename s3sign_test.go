package main

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestS3Sign(t *testing.T) {
	const (
		access = "AKIAIOSFODNN7EXAMPLE"
		secret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
		empty  = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	)
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name, method, target, payload, want string
		headers                             map[string]string
	}{
		{
			name: "get object", method: http.MethodGet, target: "https://examplebucket.s3.amazonaws.com/test.txt", payload: empty,
			headers: map[string]string{"Range": "bytes=0-9"},
			want:    "AWS4-HMAC-SHA256 Credential=" + access + "/20130524/us-east-1/s3/aws4_request,SignedHeaders=host;range;x-amz-content-sha256;x-amz-date,Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41",
		},
		{
			name: "put object", method: http.MethodPut, target: "https://examplebucket.s3.amazonaws.com/test$file.text", payload: "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072",
			headers: map[string]string{"Date": "Fri, 24 May 2013 00:00:00 GMT", "X-Amz-Storage-Class": "REDUCED_REDUNDANCY"},
			want:    "AWS4-HMAC-SHA256 Credential=" + access + "/20130524/us-east-1/s3/aws4_request,SignedHeaders=date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class,Signature=98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd",
		},
		{
			name: "bucket lifecycle", method: http.MethodGet, target: "https://examplebucket.s3.amazonaws.com/?lifecycle", payload: empty,
			want: "AWS4-HMAC-SHA256 Credential=" + access + "/20130524/us-east-1/s3/aws4_request,SignedHeaders=host;x-amz-content-sha256;x-amz-date,Signature=fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543",
		},
		{
			name: "list objects", method: http.MethodGet, target: "https://examplebucket.s3.amazonaws.com/?max-keys=2&prefix=J", payload: empty,
			want: "AWS4-HMAC-SHA256 Credential=" + access + "/20130524/us-east-1/s3/aws4_request,SignedHeaders=host;x-amz-content-sha256;x-amz-date,Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req, err := http.NewRequest(test.method, test.target, nil)
			must(t, err)
			for key, value := range test.headers {
				req.Header.Set(key, value)
			}
			s3Sign(req, s3Credentials{AccessKeyID: access, SecretAccessKey: secret}, "us-east-1", at, test.payload)
			if got := req.Header.Get("Authorization"); got != test.want {
				t.Fatalf("Authorization:\n got %s\nwant %s", got, test.want)
			}
		})
	}

	t.Run("encoding", func(t *testing.T) {
		name := "/space + percent% tilde~ café/" + strings.Repeat("x", 255)
		want := "/space%20%2B%20percent%25%20tilde~%20caf%C3%A9/" + strings.Repeat("x", 255)
		if got := s3EncodePath(name); got != want {
			t.Fatalf("encoded path = %q, want %q", got, want)
		}
	})
}
