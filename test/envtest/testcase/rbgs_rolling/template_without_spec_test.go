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

package rbgs_rolling

import (
	"encoding/json"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	workloadsv1alpha2 "sigs.k8s.io/rbgs/api/workloads/v1alpha2"
	"sigs.k8s.io/rbgs/test/envtest/testutil"
)

// templateWithoutSpecRoles is the #627 layout: the decode role's base template has
// metadata only and its container comes from leaderTemplatePatch.
const templateWithoutSpecRoles = `
- name: decode
  replicas: 1
  leaderWorkerPattern:
    size: 1
    template:
      metadata:
        labels:
          app: %s
    leaderTemplatePatch:
      spec:
        containers:
        - name: sglang
          image: registry.k8s.io/pause:3.10
`

func templateWithoutSpecRolesFor(app string) []any {
	var roles []any
	ExpectWithOffset(1, yaml.Unmarshal([]byte(fmt.Sprintf(templateWithoutSpecRoles, app)), &roles)).To(Succeed())
	return roles
}

var _ = Describe("RoleBasedGroupSet with a role template without spec", func() {
	var testNs string

	BeforeEach(func() {
		testNs = fmt.Sprintf("test-rbgs-no-spec-%d", time.Now().UnixNano())
		testutil.CreateNamespace(testNs)
	})

	AfterEach(func() {
		testutil.DeleteNamespace(testNs)
	})

	// A typed write of a child encodes the template as "spec: {containers: null}",
	// which the API server rejects, so the set never created or updated its children.
	DescribeTable("creates and updates its children without adding a template spec",
		func(strategy map[string]any) {
			setName := "pdset"
			set := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": workloadsv1alpha2.GroupVersion.String(),
				"kind":       "RoleBasedGroupSet",
				"metadata":   map[string]any{"name": setName, "namespace": testNs},
				"spec": map[string]any{
					"replicas":      int64(2),
					"groupTemplate": map[string]any{"spec": map[string]any{"roles": templateWithoutSpecRolesFor("pd")}},
				},
			}}
			if strategy != nil {
				Expect(unstructured.SetNestedMap(set.Object, strategy, "spec", "rolloutStrategy")).To(Succeed())
			}
			Expect(testutil.K8sClient.Create(testutil.Ctx, set)).To(Succeed())

			expectChildren := func(app string) {
				EventuallyWithOffset(1, func(g Gomega) {
					children := fetchChildren(testNs, setName)
					for _, child := range children {
						g.Expect(markChildPodsReady(testNs, child.Name)).To(Succeed())
					}
					g.Expect(children).To(HaveLen(2))
					for ordinal := range children {
						stored := &unstructured.Unstructured{}
						stored.SetGroupVersionKind(workloadsv1alpha2.GroupVersion.WithKind("RoleBasedGroup"))
						g.Expect(testutil.K8sClient.Get(testutil.Ctx,
							types.NamespacedName{Namespace: testNs, Name: childName(setName, ordinal)}, stored)).To(Succeed())
						roles, _, err := unstructured.NestedSlice(stored.Object, "spec", "roles")
						g.Expect(err).NotTo(HaveOccurred())
						template, _, err := unstructured.NestedMap(roles[0].(map[string]any), "leaderWorkerPattern", "template")
						g.Expect(err).NotTo(HaveOccurred())
						g.Expect(template).NotTo(HaveKey("spec"), "the child template must stay without spec")
						g.Expect(template).To(HaveKeyWithValue("metadata",
							map[string]any{"labels": map[string]any{"app": app}}))
					}
				}, timeout, interval).Should(Succeed())
			}
			expectChildren("pd")

			patch, err := json.Marshal(map[string]any{"spec": map[string]any{"groupTemplate": map[string]any{
				"spec": map[string]any{"roles": templateWithoutSpecRolesFor("pd-v2")},
			}}})
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.K8sClient.Patch(testutil.Ctx, set, client.RawPatch(types.MergePatchType, patch))).To(Succeed())
			expectChildren("pd-v2")
		},
		Entry("without a rollout strategy", nil),
		Entry("with the InPlaceUpdate strategy", map[string]any{
			"type": string(workloadsv1alpha2.InPlaceUpdateStrategyType), "maxUnavailable": int64(1),
		}),
		Entry("with the Recreate strategy", map[string]any{
			"type": string(workloadsv1alpha2.RecreateStrategyType), "maxUnavailable": int64(1),
		}),
	)
})
