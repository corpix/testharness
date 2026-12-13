package grpc

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
)

func diagnostics(show bool, headers, trailers metadata.MD, result *status.Status, d *descriptors) string {
	if !show {
		return ""
	}
	type statusRecord struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Details []json.RawMessage `json:"details"`
	}
	record := struct {
		Headers  metadata.MD  `json:"headers"`
		Trailers metadata.MD  `json:"trailers"`
		Status   statusRecord `json:"status"`
	}{metadataJSON(headers), metadataJSON(trailers), statusRecord{result.Code().String(), result.Message(), []json.RawMessage{}}}
	marshal := protojson.MarshalOptions{Resolver: d.types}
	for _, detail := range result.Proto().GetDetails() {
		data, err := marshal.Marshal(detail)
		if err != nil {
			data, _ = json.Marshal(
				map[string]string{
					"@type": detail.GetTypeUrl(),
					"value": base64.StdEncoding.EncodeToString(detail.GetValue()),
				},
			)
		}
		record.Status.Details = append(record.Status.Details, data)
	}
	data, _ := json.Marshal(record)
	return string(data) + "\n"
}

func metadataJSON(md metadata.MD) metadata.MD {
	out := make(metadata.MD, len(md))
	for key, values := range md {
		key = strings.ToLower(key)
		for _, value := range values {
			if strings.HasSuffix(key, "-bin") {
				value = base64.StdEncoding.EncodeToString([]byte(value))
			}
			out[key] = append(out[key], value)
		}
	}
	return out
}
