package main

import (
	"strconv"
	"strings"
)

const (
	maxResourcePage  = 500
	maxRecordPage    = 200
	maxRecordBody    = 1 << 20
	maxRecordPreview = 8 << 10
	maxResponseBody  = 64 << 20
	maxChildBatches  = 20
	maxConsoleRows   = 1000
	defaultBudget    = 8 << 20
	exportPageLimit  = 200
	maxExportChunk   = 512 << 10
)

type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	s = strings.Trim(s, `"`)
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*f = flexInt64(n)
	return nil
}

type flexUint64 uint64

func (f *flexUint64) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	s = strings.Trim(s, `"`)
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return err
	}
	*f = flexUint64(n)
	return nil
}

type etcdHeader struct {
	Revision flexInt64 `json:"revision"`
}

type etcdKV struct {
	Key            string    `json:"key"`
	CreateRevision flexInt64 `json:"create_revision"`
	ModRevision    flexInt64 `json:"mod_revision"`
	Version        flexInt64 `json:"version"`
	Value          string    `json:"value"`
	Lease          flexInt64 `json:"lease"`
}

type rangeRequest struct {
	Key        string `json:"key"`
	RangeEnd   string `json:"range_end,omitempty"`
	Limit      string `json:"limit,omitempty"`
	Revision   string `json:"revision,omitempty"`
	SortOrder  string `json:"sort_order,omitempty"`
	SortTarget string `json:"sort_target,omitempty"`
	KeysOnly   bool   `json:"keys_only,omitempty"`
}

type rangeResponse struct {
	Header etcdHeader `json:"header"`
	Kvs    []etcdKV   `json:"kvs"`
	Count  flexInt64  `json:"count"`
	More   bool       `json:"more"`
}

type statusResponse struct {
	Header    etcdHeader `json:"header"`
	Version   string     `json:"version"`
	DbSize    flexInt64  `json:"dbSize"`
	Leader    flexUint64 `json:"leader"`
	RaftIndex flexUint64 `json:"raftIndex"`
	RaftTerm  flexUint64 `json:"raftTerm"`
}
