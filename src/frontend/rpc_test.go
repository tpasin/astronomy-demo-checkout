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
	"net"
	"testing"

	pb "github.com/GoogleCloudPlatform/microservices-demo/src/frontend/genproto"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// errorAdServer returns UNAVAILABLE for every GetAds call, simulating an ad
// service that is down or unreachable.
type errorAdServer struct {
	pb.UnimplementedAdServiceServer
}

func (s *errorAdServer) GetAds(context.Context, *pb.AdRequest) (*pb.AdResponse, error) {
	return nil, status.Error(codes.Unavailable, "ad service unavailable")
}

// emptyAdServer returns a successful response with zero ads, simulating an ad
// service that is up but returns no content.
type emptyAdServer struct {
	pb.UnimplementedAdServiceServer
}

func (s *emptyAdServer) GetAds(context.Context, *pb.AdRequest) (*pb.AdResponse, error) {
	return &pb.AdResponse{}, nil
}

func startAdTestServer(t *testing.T, srv pb.AdServiceServer) (*grpc.ClientConn, func()) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	s := grpc.NewServer()
	pb.RegisterAdServiceServer(s, srv)
	go s.Serve(lis)
	cleanup := func() {
		s.Stop()
		lis.Close()
	}
	conn, err := grpc.NewClient(lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		cleanup()
		t.Fatalf("failed to create client: %v", err)
	}
	return conn, func() {
		conn.Close()
		cleanup()
	}
}

// TestGetAdReturnsErrorOnGRPCFailure verifies that getAd returns an error
// instead of panicking when the ad service returns a gRPC error.
//
// Before the fix, the generated GetAds client returned (nil, err) on failure,
// and the code called resp.GetAds() on the nil resp, causing a nil-pointer
// dereference panic. Every page that calls chooseAd (home, product) would
// crash with a 500 and an ERROR log, driving the frontend error rate above
// the 20% alert threshold whenever the ad service was slow or unavailable.
func TestGetAdReturnsErrorOnGRPCFailure(t *testing.T) {
	conn, cleanup := startAdTestServer(t, &errorAdServer{})
	defer cleanup()

	fe := &frontendServer{adSvcConn: conn}
	ads, err := fe.getAd(context.Background(), []string{})
	if err == nil {
		t.Fatal("expected error from ad service returning UNAVAILABLE, got nil")
	}
	if ads != nil {
		t.Errorf("expected nil ads on error, got %v", ads)
	}
}

// TestChooseAdReturnsNilOnEmptyAds verifies that chooseAd does not panic
// when the ad service returns an empty ad list with no error.
//
// Before the fix, rand.Intn(len(ads)) was called with len(ads)==0, which
// panics with "invalid argument to Intn".
func TestChooseAdReturnsNilOnEmptyAds(t *testing.T) {
	conn, cleanup := startAdTestServer(t, &emptyAdServer{})
	defer cleanup()

	fe := &frontendServer{adSvcConn: conn}
	log := logrus.New()
	ad := fe.chooseAd(context.Background(), []string{}, log)
	if ad != nil {
		t.Errorf("expected nil ad for empty ad list, got %v", ad)
	}
}

// TestChooseAdReturnsNilOnGRPCError verifies the full path: chooseAd should
// gracefully return nil (not panic) when the underlying ad service is
// unavailable.
func TestChooseAdReturnsNilOnGRPCError(t *testing.T) {
	conn, cleanup := startAdTestServer(t, &errorAdServer{})
	defer cleanup()

	fe := &frontendServer{adSvcConn: conn}
	log := logrus.New()
	ad := fe.chooseAd(context.Background(), []string{}, log)
	if ad != nil {
		t.Errorf("expected nil ad when ad service is unavailable, got %v", ad)
	}
}
