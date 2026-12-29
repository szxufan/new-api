package common

import (
	"strings"
	"testing"
)

func TestValidateURLWithFetchSetting_AllowedPorts(t *testing.T) {
	tests := []struct {
		name           string
		urlStr         string
		allowedPorts   []string
		allowPrivateIp bool
		wantErrs       []string
		notWantErrs    []string
	}{
		{
			name:         "port 8000 allowed when listed",
			urlStr:       "https://cdn.example.com:8000/video.mp4",
			allowedPorts: []string{"80", "443", "8080", "8443", "8000"},
		},
		{
			name:         "port 8000 allowed via range",
			urlStr:       "https://cdn.example.com:8000/video.mp4",
			allowedPorts: []string{"80", "443", "8000-9000"},
		},
		{
			name:         "port 8000 rejected by default ports",
			urlStr:       "https://cdn.example.com:8000/video.mp4",
			allowedPorts: []string{"80", "443", "8080", "8443"},
			wantErrs:     []string{"port 8000 is not allowed (allowed ports: 80,443,8080,8443)"},
		},
		{
			name:         "empty allowed ports allow all ports",
			urlStr:       "https://cdn.example.com:8000/video.mp4",
			allowedPorts: []string{},
		},
		{
			name:         "invalid port configuration rejected",
			urlStr:       "https://cdn.example.com:443/video.mp4",
			allowedPorts: []string{"70000"},
			wantErrs:     []string{"invalid port configuration"},
		},
		{
			name:         "port and private IP violations are both reported",
			urlStr:       "http://192.168.1.10:8000/video.mp4",
			allowedPorts: []string{"80", "443", "8080", "8443"},
			wantErrs: []string{
				"port 8000 is not allowed (allowed ports: 80,443,8080,8443)",
				"private IP address not allowed: 192.168.1.10 (allow_private_ip is false)",
			},
		},
		{
			name:         "port allowed but private IP rejected",
			urlStr:       "http://192.168.1.10:8000/video.mp4",
			allowedPorts: []string{"80", "443", "8080", "8443", "8000"},
			wantErrs:     []string{"private IP address not allowed: 192.168.1.10 (allow_private_ip is false)"},
			notWantErrs:  []string{"port 8000 is not allowed"},
		},
		{
			name:           "port and private IP allowed",
			urlStr:         "http://192.168.1.10:8000/video.mp4",
			allowedPorts:   []string{"80", "443", "8080", "8443", "8000"},
			allowPrivateIp: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateURLWithFetchSetting(tt.urlStr, true, tt.allowPrivateIp, false, false, nil, nil, tt.allowedPorts, false)
			if len(tt.wantErrs) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %v, got nil", tt.wantErrs)
			}
			for _, wantErr := range tt.wantErrs {
				if !strings.Contains(err.Error(), wantErr) {
					t.Fatalf("error = %v, want contains %q", err, wantErr)
				}
			}
			for _, notWantErr := range tt.notWantErrs {
				if strings.Contains(err.Error(), notWantErr) {
					t.Fatalf("error = %v, want not contains %q", err, notWantErr)
				}
			}
		})
	}
}
