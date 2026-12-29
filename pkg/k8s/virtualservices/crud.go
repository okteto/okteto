// Copyright 2023 The Okteto Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package virtualservices

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

// Resource is the resource of the istio virtual services. v1beta1 is served by every supported version of Istio
var Resource = schema.GroupVersionResource{Group: "networking.istio.io", Version: "v1beta1", Resource: "virtualservices"}

// Create creates an istio virtual service
func Create(ctx context.Context, vs *unstructured.Unstructured, c dynamic.Interface) error {
	_, err := c.Resource(Resource).Namespace(vs.GetNamespace()).Create(ctx, vs, metav1.CreateOptions{})
	return err
}

// Update updates an istio virtual service
func Update(ctx context.Context, vs *unstructured.Unstructured, c dynamic.Interface) error {
	_, err := c.Resource(Resource).Namespace(vs.GetNamespace()).Update(ctx, vs, metav1.UpdateOptions{})
	return err
}

// Get gets an istio virtual service by name
func Get(ctx context.Context, name, namespace string, c dynamic.Interface) (*unstructured.Unstructured, error) {
	return c.Resource(Resource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
}

// Patch applies a JSON merge patch to an istio virtual service: only the fields of the patch change
func Patch(ctx context.Context, name, namespace string, patch []byte, c dynamic.Interface) error {
	_, err := c.Resource(Resource).Namespace(namespace).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}
