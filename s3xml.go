package main

import (
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

type s3ListResult struct {
	XMLName               xml.Name       `xml:"ListBucketResult"`
	Name                  string         `xml:"Name"`
	Prefix                string         `xml:"Prefix"`
	EncodingType          string         `xml:"EncodingType"`
	IsTruncated           bool           `xml:"IsTruncated"`
	NextContinuationToken string         `xml:"NextContinuationToken"`
	Contents              []s3ListObject `xml:"Contents"`
	CommonPrefixes        []s3ListPrefix `xml:"CommonPrefixes"`
}

type s3ListPrefix struct {
	Prefix string `xml:"Prefix"`
}

type s3ListObject struct {
	Key          string    `xml:"Key"`
	LastModified time.Time `xml:"LastModified"`
	ETag         string    `xml:"ETag"`
	Size         int64     `xml:"Size"`
}

type s3ErrorDocument struct {
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

type s3Error struct {
	Status  int
	Code    string
	Message string
	Region  string
}

func (e *s3Error) Error() string {
	label := strings.TrimSpace(e.Code)
	if label == "" {
		label = fmt.Sprintf("HTTP %d", e.Status)
	}
	message := strings.TrimSpace(e.Message)
	if message != "" {
		label += ": " + message
	}
	if e.Region != "" {
		label += " (set region: " + e.Region + ")"
	}
	return "S3 " + label
}

func s3Status(err error) int {
	for err != nil {
		if value, ok := err.(*s3Error); ok {
			return value.Status
		}
		value, ok := err.(interface{ Unwrap() error })
		if !ok {
			break
		}
		err = value.Unwrap()
	}
	return 0
}

func s3ETag(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		return value[1 : len(value)-1]
	}
	return value
}

func s3IfMatch(value string) string {
	if value == "" || strings.HasPrefix(value, `W/"`) || strings.HasPrefix(value, `"`) {
		return value
	}
	return `"` + value + `"`
}
