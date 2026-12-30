package main

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"testing/fstest"

	ext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	extensions "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/typed/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

type testCRDs struct {
	extensions.CustomResourceDefinitionInterface
	calls  []string
	reject string
}

func (c *testCRDs) Get(context.Context, string, metav1.GetOptions) (*ext.CustomResourceDefinition, error) {
	return &ext.CustomResourceDefinition{ObjectMeta: metav1.ObjectMeta{ResourceVersion: "42"}}, nil
}

func (c *testCRDs) Patch(_ context.Context, name string, kind types.PatchType, data []byte, opts metav1.PatchOptions, _ ...string) (*ext.CustomResourceDefinition, error) {
	if kind != types.MergePatchType || !bytes.Contains(data, []byte(`"resourceVersion":"42"`)) {
		return nil, errors.New("missing optimistic lock")
	}
	if slices.Contains(opts.DryRun, metav1.DryRunAll) {
		name = "validate " + name
	}
	c.calls = append(c.calls, name)
	if name == c.reject {
		return nil, errors.New("rejected")
	}
	return nil, nil
}

func TestUpgradeCRDs(t *testing.T) {
	files := fstest.MapFS{}
	for _, name := range []string{"vmprofiles", "vmtenants"} {
		files[name+".yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: ` + name + `.compute.fairport.ai}
spec: {group: compute.fairport.ai, names: {plural: ` + name + `}}`)}
	}
	a, b := "vmprofiles.compute.fairport.ai", "vmtenants.compute.fairport.ai"
	want := []string{"validate " + a, "validate " + b, a, b}
	for _, stop := range []int{1, 2, 3} {
		c := &testCRDs{reject: want[stop]}
		if err := upgradeCRDs(t.Context(), c, files); err == nil || !slices.Equal(c.calls, want[:stop+1]) {
			t.Fatalf("expected failure at %s, got %v, %v", c.reject, c.calls, err)
		}
	}
	c := &testCRDs{}
	if err := upgradeCRDs(t.Context(), c, files); err != nil || !slices.Equal(c.calls, want) {
		t.Fatalf("upgrade: %v, %v", c.calls, err)
	}
}
