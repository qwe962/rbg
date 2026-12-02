/*
Copyright 2026 The RBG Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package workloads

import (
	"context"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	workloadsv1alpha2 "sigs.k8s.io/rbgs/api/workloads/v1alpha2"
)

// createGroupSetChild and updateGroupSetChild write a whole child RoleBasedGroup
// without the null a typed write adds to a Pod template stored without a spec.
//
// A role may define its base template with metadata only and take its containers
// from leaderTemplatePatch (#627). PodSpec.containers has no omitempty, so encoding
// the typed child turns such a template into "spec: {containers: null}", which the
// API server rejects; every create and full update of the child then fails. Such a
// child is sent as unstructured with that spec dropped, and the response is decoded
// back into child so callers see the stored object as after a typed write. Any other
// child is written typed, exactly as before.
func createGroupSetChild(ctx context.Context, c client.Client, child *workloadsv1alpha2.RoleBasedGroup) error {
	return writeGroupSetChild(child,
		func() error { return c.Create(ctx, child) },
		func(u *unstructured.Unstructured) error { return c.Create(ctx, u) })
}

func updateGroupSetChild(ctx context.Context, c client.Client, child *workloadsv1alpha2.RoleBasedGroup) error {
	return writeGroupSetChild(child,
		func() error { return c.Update(ctx, child) },
		func(u *unstructured.Unstructured) error { return c.Update(ctx, u) })
}

// patchGroupSetChild patches child as before unless it has a template without spec.
// A merge patch of the roles list replaces the whole list as encoded from the typed
// child, so such a child is updated as unstructured instead; child carries the
// resourceVersion the patch would have locked on, so a conflict is reported the same way.
func patchGroupSetChild(
	ctx context.Context, c client.Client, child *workloadsv1alpha2.RoleBasedGroup, patch client.Patch,
) error {
	return writeGroupSetChild(child,
		func() error { return c.Patch(ctx, child, patch) },
		func(u *unstructured.Unstructured) error { return c.Update(ctx, u) })
}

func writeGroupSetChild(
	child *workloadsv1alpha2.RoleBasedGroup, writeTyped func() error, writeUnstructured func(*unstructured.Unstructured) error,
) error {
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(child)
	if err != nil {
		return err
	}
	if !dropEmptyTemplateSpecs(content) {
		return writeTyped()
	}
	u := &unstructured.Unstructured{Object: content}
	u.SetGroupVersionKind(workloadsv1alpha2.SchemeGroupVersion.WithKind("RoleBasedGroup"))
	if err := writeUnstructured(u); err != nil {
		return err
	}
	return runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, child)
}

// dropEmptyTemplateSpecs removes the spec of every "template" whose spec is only
// the "containers: null" an empty PodSpec encodes to, and reports whether it removed
// any. A template with any container or other Pod field set is left as it is.
func dropEmptyTemplateSpecs(value any) bool {
	dropped := false
	switch v := value.(type) {
	case map[string]any:
		if template, ok := v["template"].(map[string]any); ok {
			if spec, ok := template["spec"].(map[string]any); ok && len(spec) == 1 {
				if containers, found := spec["containers"]; found && containers == nil {
					delete(template, "spec")
					dropped = true
				}
			}
		}
		for _, field := range v {
			dropped = dropEmptyTemplateSpecs(field) || dropped
		}
	case []any:
		for _, item := range v {
			dropped = dropEmptyTemplateSpecs(item) || dropped
		}
	}
	return dropped
}
