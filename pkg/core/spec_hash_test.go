package core

import (
	"context"
	"testing"

	"go.uber.org/zap"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/Netcracker/qubership-nosqldb-operator-core/pkg/constants"
)

const testConfigMapName = "last-applied-configuration-info"

func testSpecHashScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add core v1 to scheme: %v", err)
	}
	return scheme
}

func testSpecHashContext(t *testing.T, scheme *runtime.Scheme, c client.Client) ExecutionContext {
	t.Helper()
	return GetExecutionContext(map[string]interface{}{
		constants.ContextSpec: &v1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "mongodb", Namespace: testNamespace, UID: "test-uid"},
		},
		constants.ContextRequest: reconcile.Request{
			NamespacedName: types.NamespacedName{Name: "mongodb", Namespace: testNamespace},
		},
		constants.ContextClient:               c,
		constants.ContextSchema:               scheme,
		constants.ContextLogger:               zap.NewNop(),
		constants.ContextHashConfigMap:        testConfigMapName,
		constants.ContextPendingSpecConfigMap: &pendingSpecConfigMap{},
	})
}

func TestSpecHashesAreStagedUntilCommit(t *testing.T) {
	scheme := testSpecHashScheme(t)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	ctx := testSpecHashContext(t, scheme, c)
	key := types.NamespacedName{Name: testConfigMapName, Namespace: testNamespace}

	changed, err := CheckSpecChange(ctx, map[string]string{"image": "v1"}, "mongo-cluster")
	if err != nil {
		t.Fatalf("CheckSpecChange() error = %v", err)
	}
	if !changed {
		t.Fatal("expected first CheckSpecChange to report a change")
	}

	cm := &v1.ConfigMap{}
	if err := c.Get(context.Background(), key, cm); !apierrors.IsNotFound(err) {
		t.Fatalf("ConfigMap must not be written before commit, got err = %v", err)
	}

	changed, err = CheckSpecChange(ctx, map[string]string{"image": "v1"}, "mongo-cluster")
	if err != nil {
		t.Fatalf("CheckSpecChange() error = %v", err)
	}
	if changed {
		t.Fatal("expected repeated CheckSpecChange to use staged hash")
	}

	if err := commitSpecConfigMap(ctx); err != nil {
		t.Fatalf("commitSpecConfigMap() error = %v", err)
	}
	if err := c.Get(context.Background(), key, cm); err != nil {
		t.Fatalf("ConfigMap was not created after commit: %v", err)
	}
	if cm.Data["mongo-cluster"] == "" {
		t.Fatal("expected mongo-cluster hash to be stored after commit")
	}
}

func TestDeleteSpecConfigMapClearsPendingHashes(t *testing.T) {
	scheme := testSpecHashScheme(t)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	ctx := testSpecHashContext(t, scheme, c)

	changed, err := CheckSpecChange(ctx, map[string]string{"image": "v1"}, "mongo-cluster")
	if err != nil || !changed {
		t.Fatalf("CheckSpecChange() = %v, %v; want true, nil", changed, err)
	}

	if err := DeleteSpecConfigMap(ctx); err != nil {
		t.Fatalf("DeleteSpecConfigMap() error = %v", err)
	}

	changed, err = CheckSpecChange(ctx, map[string]string{"image": "v1"}, "mongo-cluster")
	if err != nil {
		t.Fatalf("CheckSpecChange() error = %v", err)
	}
	if !changed {
		t.Fatal("expected CheckSpecChange to report a change after pending hashes were cleared")
	}
}

func TestHasSpecChangedPreservesExistingConfigMapDataOnCommit(t *testing.T) {
	existing := &v1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: testConfigMapName, Namespace: testNamespace},
		Data: map[string]string{
			"spec-summary":  "old-summary",
			"mongo-cluster": "old-cluster",
			"TLS":           "tls-hash",
		},
	}
	scheme := testSpecHashScheme(t)
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()
	ctx := testSpecHashContext(t, scheme, c)
	key := types.NamespacedName{Name: testConfigMapName, Namespace: testNamespace}

	changed, err := CheckSpecChange(ctx, map[string]string{"image": "v1"}, "mongo-cluster")
	if err != nil || !changed {
		t.Fatalf("CheckSpecChange() = %v, %v; want true, nil", changed, err)
	}
	if err := commitSpecConfigMap(ctx); err != nil {
		t.Fatalf("commitSpecConfigMap() error = %v", err)
	}

	cm := &v1.ConfigMap{}
	if err := c.Get(context.Background(), key, cm); err != nil {
		t.Fatalf("failed to get ConfigMap: %v", err)
	}
	if cm.Data["spec-summary"] != "old-summary" || cm.Data["TLS"] != "tls-hash" {
		t.Fatalf("unrelated ConfigMap data changed: %v", cm.Data)
	}
	if cm.Data["mongo-cluster"] == "old-cluster" || cm.Data["mongo-cluster"] == "" {
		t.Fatalf("expected mongo-cluster hash to be updated, got %q", cm.Data["mongo-cluster"])
	}
}
