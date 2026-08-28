// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc/keepalive"
)

// defaultServerMinPingTime is EnforcementPolicy.MinTime as defaulted by
// grpc-go and by grpc-java's permitKeepAliveTime. None of the services the
// checkout service talks to override it, so it bounds what the client may send.
const defaultServerMinPingTime = 5 * time.Minute

// checkClientKeepalive states the invariant the checkout service's outbound
// gRPC connections must satisfy: keepalive has to be enabled, and it has to
// stay within what an unconfigured gRPC server accepts.
func checkClientKeepalive(kp keepalive.ClientParameters) error {
	if kp.Time <= 0 {
		return fmt.Errorf("no keepalive ping interval configured: dead subchannels are only discovered by the next RPC, which fails UNAVAILABLE")
	}
	if kp.PermitWithoutStream {
		return fmt.Errorf("PermitWithoutStream is set: default server policies strike pings sent with no active stream, and three strikes earn GOAWAY(too_many_pings)")
	}
	if kp.Time < defaultServerMinPingTime {
		return fmt.Errorf("ping interval %v is below the default server EnforcementPolicy.MinTime %v, which earns GOAWAY(too_many_pings)", kp.Time, defaultServerMinPingTime)
	}
	if kp.Timeout <= 0 || kp.Timeout >= kp.Time {
		return fmt.Errorf("ping timeout %v must be positive and shorter than the ping interval %v", kp.Timeout, kp.Time)
	}
	return nil
}

func TestGRPCClientKeepalive(t *testing.T) {
	if err := checkClientKeepalive(grpcClientKeepalive()); err != nil {
		t.Fatalf("grpcClientKeepalive() is not a safe configuration: %v", err)
	}
}

// TestGRPCClientKeepaliveRejectsKnownRegressions is the negative control for
// checkClientKeepalive: both configurations below have shipped on this branch
// and both drive UNAVAILABLE errors out of the checkout path.
func TestGRPCClientKeepaliveRejectsKnownRegressions(t *testing.T) {
	tests := []struct {
		name string
		kp   keepalive.ClientParameters
	}{
		{
			name: "keepalive dropped entirely",
			kp:   keepalive.ClientParameters{},
		},
		{
			name: "30s pings without a stream, violating the default server enforcement policy",
			kp: keepalive.ClientParameters{
				Time:                30 * time.Second,
				Timeout:             10 * time.Second,
				PermitWithoutStream: true,
			},
		},
		{
			name: "ping timeout longer than the ping interval",
			kp: keepalive.ClientParameters{
				Time:    5 * time.Minute,
				Timeout: 10 * time.Minute,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkClientKeepalive(tt.kp); err == nil {
				t.Errorf("checkClientKeepalive(%+v) accepted a known-bad configuration", tt.kp)
			}
		})
	}
}
