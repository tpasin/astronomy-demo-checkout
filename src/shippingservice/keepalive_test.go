// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
)

// defaultServerMinPingTime is EnforcementPolicy.MinTime as defaulted by
// grpc-go. The OpenTelemetry collector this service exports to does not
// override it, so it bounds what the client may send.
const defaultServerMinPingTime = 5 * time.Minute

// checkClientKeepalive states the invariant this service's outbound gRPC
// connections must satisfy: keepalive has to be enabled, and it has to stay
// within what an unconfigured gRPC server accepts.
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
// checkClientKeepalive: both configurations below have shipped on this branch.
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

// TestMustConnGRPCDoesNotBlockOnUnreachableTarget verifies that mustConnGRPC
// uses grpc.NewClient (non-blocking) rather than grpc.DialContext with
// grpc.WithBlock(). The old implementation blocked for up to 3 seconds and
// panicked if the collector was unreachable, crashing the shipping service
// on startup whenever the collector was slow or restarting.
func TestMustConnGRPCDoesNotBlockOnUnreachableTarget(t *testing.T) {
	// Use a port that is virtually guaranteed to have no listener.
	addr := "127.0.0.1:1"
	var conn *grpc.ClientConn

	// mustConnGRPC should return quickly because grpc.NewClient is non-blocking.
	done := make(chan struct{})
	go func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("mustConnGRPC panicked on unreachable target: %v", r)
			}
			close(done)
		}()
		mustConnGRPC(context.Background(), &conn, addr)
	}()

	select {
	case <-done:
		// Success: mustConnGRPC returned without blocking.
	case <-time.After(5 * time.Second):
		t.Fatal("mustConnGRPC blocked for 5 seconds on unreachable target; it should use non-blocking grpc.NewClient")
	}

	if conn == nil {
		t.Fatal("mustConnGRPC did not set the connection")
	}
	conn.Close()
}
