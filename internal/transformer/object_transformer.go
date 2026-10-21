/*
SPDX-FileCopyrightText: 2026 SAP SE or an SAP affiliate company and valkey-operator contributors
SPDX-License-Identifier: Apache-2.0
*/

package transformer

import (
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// normalizedImageContainers are the StatefulSet container names whose images come from
// ghcr.io/jaroslav-viravec (valkey, valkey-sentinel, redis-exporter). Their tags are
// normalized to plain semver; the chart's other containers (os-shell volume-permissions,
// kubectl) keep their docker.io/bitnami images untouched.
var normalizedImageContainers = map[string]bool{
	"valkey":   true,
	"sentinel": true,
	"metrics":  true,
}

type objectTransformer struct{}

func NewObjectTransformer() *objectTransformer {
	return &objectTransformer{}
}

func (t *objectTransformer) TransformObjects(namespace string, name string, objects []client.Object) ([]client.Object, error) {
	for i := 0; i < len(objects); i++ {
		if statefulSet := asStatefulSet(objects[i]); statefulSet != nil {
			if len(statefulSet.Spec.Template.Spec.TopologySpreadConstraints) == 0 {
				statefulSet.Spec.Template.Spec.TopologySpreadConstraints = []corev1.TopologySpreadConstraint{
					{
						MaxSkew:            1,
						TopologyKey:        "kubernetes.io/hostname",
						WhenUnsatisfiable:  corev1.ScheduleAnyway,
						NodeAffinityPolicy: &[]corev1.NodeInclusionPolicy{corev1.NodeInclusionPolicyHonor}[0],
						NodeTaintsPolicy:   &[]corev1.NodeInclusionPolicy{corev1.NodeInclusionPolicyHonor}[0],
					},
				}
			}
			for j := 0; j < len(statefulSet.Spec.Template.Spec.TopologySpreadConstraints); j++ {
				constraint := &statefulSet.Spec.Template.Spec.TopologySpreadConstraints[j]
				if constraint.LabelSelector == nil && len(constraint.MatchLabelKeys) == 0 {
					constraint.LabelSelector = statefulSet.Spec.Selector
					constraint.MatchLabelKeys = []string{"controller-revision-hash"}
				}
			}
			normalizeImageTags(statefulSet)
			objects[i] = asUnstructurable(statefulSet)
		}
	}
	// TODO: set persistentVolumeClaimRetentionPolicy to Delete (available from 1.27; unless chart natively supports it)
	return objects, nil
}

// normalizeImageTags rewrites the valkey, sentinel and metrics container images to a
// plain-semver tag. parameters.yaml points these containers at ghcr.io/jaroslav-viravec,
// but the Bitnami chart's default tags are "<semver>-debian-12-rN"; when the Valkey CR
// does not pin spec.version those suffixed tags leak through and do not exist in our
// registry. Stripping the suffix yields the plain semver our images are published with,
// and leaves an already-plain tag (e.g. one coming from spec.version) unchanged.
func normalizeImageTags(statefulSet *appsv1.StatefulSet) {
	containers := statefulSet.Spec.Template.Spec.Containers
	for i := range containers {
		if normalizedImageContainers[containers[i].Name] {
			containers[i].Image = stripBitnamiOSSuffix(containers[i].Image)
		}
	}
}

// stripBitnamiOSSuffix removes a Bitnami OS-flavour tag suffix ("-debian-12-r0") from an
// image reference, keeping registry, repository and the plain semver. References without
// that suffix, or pinned by digest ("@sha256:..."), are returned unchanged.
func stripBitnamiOSSuffix(image string) string {
	if strings.Contains(image, "@") {
		return image
	}
	colon := strings.LastIndex(image, ":")
	if colon <= strings.LastIndex(image, "/") {
		return image
	}
	repo, tag := image[:colon], image[colon+1:]
	if i := strings.Index(tag, "-debian"); i >= 0 {
		tag = tag[:i]
	}
	return repo + ":" + tag
}

func asStatefulSet(object client.Object) *appsv1.StatefulSet {
	if statefulSet, ok := object.(*appsv1.StatefulSet); ok {
		return statefulSet
	}
	if object, ok := object.(*unstructured.Unstructured); ok && (object.GetObjectKind().GroupVersionKind() == schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "StatefulSet"}) {
		statefulSet := &appsv1.StatefulSet{}
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, statefulSet); err != nil {
			panic(err)
		}
		return statefulSet
	}
	return nil
}

func asUnstructurable(object client.Object) *unstructured.Unstructured {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(object)
	if err != nil {
		panic(err)
	}
	return &unstructured.Unstructured{Object: m}
}
