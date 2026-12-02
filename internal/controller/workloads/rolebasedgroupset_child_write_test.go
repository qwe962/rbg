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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	workloadsv1alpha2 "sigs.k8s.io/rbgs/api/workloads/v1alpha2"
)

func TestGroupSetChildWrites_TemplateWithoutSpec(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, workloadsv1alpha2.AddToScheme(scheme))

	newChild := func(baseSpec corev1.PodSpec) *workloadsv1alpha2.RoleBasedGroup {
		return &workloadsv1alpha2.RoleBasedGroup{
			ObjectMeta: metav1.ObjectMeta{Name: "pdset-0", Namespace: "default"},
			Spec: workloadsv1alpha2.RoleBasedGroupSpec{Roles: []workloadsv1alpha2.RoleSpec{{
				Name:     "decode",
				Replicas: ptr.To[int32](1),
				Pattern: workloadsv1alpha2.Pattern{LeaderWorkerPattern: &workloadsv1alpha2.LeaderWorkerPattern{
					Size: ptr.To[int32](1),
					TemplateSource: workloadsv1alpha2.TemplateSource{Template: &corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "pd"}},
						Spec:       baseSpec,
					}},
				}},
			}}},
		}
	}
	withContainer := corev1.PodSpec{Containers: []corev1.Container{{Name: "sglang", Image: "pause"}}}

	tests := []struct {
		name             string
		baseSpec         corev1.PodSpec
		wantUnstructured bool
	}{
		{name: "template without spec is sent without spec", baseSpec: corev1.PodSpec{}, wantUnstructured: true},
		{name: "template with spec is written typed", baseSpec: withContainer, wantUnstructured: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent []client.Object
			record := func(obj client.Object) {
				if u, ok := obj.(*unstructured.Unstructured); ok {
					sent = append(sent, u.DeepCopy())
					return
				}
				sent = append(sent, obj.DeepCopyObject().(client.Object))
			}
			c := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
				Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
					record(obj)
					return c.Create(ctx, obj, opts...)
				},
				Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
					record(obj)
					return c.Update(ctx, obj, opts...)
				},
			}).Build()

			child := newChild(tt.baseSpec)
			require.NoError(t, createGroupSetChild(context.TODO(), c, child))
			assert.NotEmpty(t, child.ResourceVersion, "the stored object is decoded back into child")

			child.Labels = map[string]string{"updated": "true"}
			require.NoError(t, updateGroupSetChild(context.TODO(), c, child))

			stored := &workloadsv1alpha2.RoleBasedGroup{}
			require.NoError(t, c.Get(context.TODO(), client.ObjectKeyFromObject(child), stored))
			assert.Equal(t, "true", stored.Labels["updated"])
			assert.Equal(t, tt.baseSpec, stored.Spec.Roles[0].LeaderWorkerPattern.Template.Spec)

			require.Len(t, sent, 2)
			for _, obj := range sent {
				u, isUnstructured := obj.(*unstructured.Unstructured)
				require.Equal(t, tt.wantUnstructured, isUnstructured, "%T", obj)
				if !isUnstructured {
					continue
				}
				roles, _, err := unstructured.NestedSlice(u.Object, "spec", "roles")
				require.NoError(t, err)
				template := roles[0].(map[string]any)["leaderWorkerPattern"].(map[string]any)["template"].(map[string]any)
				assert.NotContains(t, template, "spec")
				assert.Equal(t, map[string]any{"labels": map[string]any{"app": "pd"}}, template["metadata"])
			}
		})
	}
}
