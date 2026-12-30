package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"

	api "github.com/fairport-io/fairport-io/apps/fairport-vm-operator/api/v1alpha1"
	ext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	extensions "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/typed/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/yaml"
)

func upgradeCRDs(ctx context.Context, crds extensions.CustomResourceDefinitionInterface, dir fs.FS) error {
	files, err := fs.Glob(dir, "*.yaml")
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no VM CRDs mounted")
	}
	type patch struct {
		name string
		data []byte
	}
	var pending []patch
	for _, file := range files {
		data, err := fs.ReadFile(dir, file)
		if err != nil {
			return err
		}
		var desired ext.CustomResourceDefinition
		if err := yaml.UnmarshalStrict(data, &desired); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		if desired.APIVersion != ext.SchemeGroupVersion.String() || desired.Kind != "CustomResourceDefinition" ||
			desired.Spec.Group != api.GroupVersion.Group || desired.Name != desired.Spec.Names.Plural+"."+desired.Spec.Group {
			return fmt.Errorf("%s: expected a VM CRD", file)
		}
		current, err := crds.Get(ctx, desired.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		for _, old := range current.Spec.Versions {
			if !slices.ContainsFunc(desired.Spec.Versions, func(v ext.CustomResourceDefinitionVersion) bool { return v.Name == old.Name }) {
				return fmt.Errorf("refusing to remove version %s of %s", old.Name, desired.Name)
			}
		}
		// Keep Helm metadata and reject races between validation and the actual patch.
		body, err := json.Marshal(map[string]any{
			"metadata": map[string]string{"resourceVersion": current.ResourceVersion},
			"spec":     desired.Spec,
		})
		if err != nil {
			return err
		}
		pending = append(pending, patch{desired.Name, body})
	}
	for _, dryRun := range [][]string{{metav1.DryRunAll}, nil} {
		opts := metav1.PatchOptions{DryRun: dryRun, FieldManager: "fairport-crd-upgrade", FieldValidation: metav1.FieldValidationStrict}
		for _, p := range pending {
			if _, err := crds.Patch(ctx, p.name, types.MergePatchType, p.data, opts); err != nil {
				return fmt.Errorf("patch %s: %w", p.name, err)
			}
		}
	}
	return nil
}
