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
	"testing"

	pb "github.com/GoogleCloudPlatform/microservices-demo/src/frontend/genproto"
)

// TestCartSize covers the cart badge / checkout item count. Returning len(items)
// undercounts every cart holding more than one unit of a product.
func TestCartSize(t *testing.T) {
	tests := []struct {
		name  string
		items []*pb.CartItem
		want  int
	}{
		{name: "empty cart", items: nil, want: 0},
		{
			name:  "single line, single unit",
			items: []*pb.CartItem{{ProductId: "abc001", Quantity: 1}},
			want:  1,
		},
		{
			name:  "single line, multiple units",
			items: []*pb.CartItem{{ProductId: "abc001", Quantity: 4}},
			want:  4,
		},
		{
			name: "multiple lines with multiple units",
			items: []*pb.CartItem{
				{ProductId: "abc001", Quantity: 2},
				{ProductId: "abc002", Quantity: 3},
				{ProductId: "abc003", Quantity: 1},
			},
			want: 6,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cartSize(tt.items); got != tt.want {
				t.Errorf("cartSize() = %d, want %d", got, tt.want)
			}
		})
	}
}
