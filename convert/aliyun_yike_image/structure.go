// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package aliyunyikeimage registers Alibaba Cloud Wanjing Yike image codec functions.
package aliyunyikeimage

import (
	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// Register binds Alibaba Cloud Yike image conversion functions on the registry.
func Register(r *structure.Registry) { imaging.Register(r, "aliyun_yike_image") }
