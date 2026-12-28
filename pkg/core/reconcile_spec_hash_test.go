package core

import (
	"context"
	"errors"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	cTypes "github.com/Netcracker/qubership-nosqldb-operator-core/pkg/types"
)

type testCommonReconciler struct {
	instance  *batchv1.Job
	spec      interface{}
	condition *cTypes.ServiceStatusCondition
}

func (r *testCommonReconciler) UpdateStatus(condition cTypes.ServiceStatusCondition) {
	r.condition = &condition
}
func (r *testCommonReconciler) UpdateDRStatus(cTypes.DisasterRecoveryStatus) {}
func (r *testCommonReconciler) GetStatus() *cTypes.ServiceStatusCondition {
	return r.condition
}
func (r *testCommonReconciler) GetSpec() interface{}                                { return r.spec }
func (r *testCommonReconciler) GetConfigMapName() string                            { return testConfigMapName }
func (r *testCommonReconciler) SetServiceInstance(client.Client, reconcile.Request) {}
func (r *testCommonReconciler) GetInstance() client.Object                          { return r.instance }
func (r *testCommonReconciler) GetDeploymentVersion() string                        { return "" }
func (r *testCommonReconciler) GetConsulRegistration() *cTypes.ConsulRegistration {
	return nil
}
func (r *testCommonReconciler) GetConsulServiceRegistrations() map[string]*cTypes.AgentServiceRegistration {
	return nil
}
func (r *testCommonReconciler) GetMessage() string                { return "" }
func (r *testCommonReconciler) UpdatePassword() Executable        { return nil }
func (r *testCommonReconciler) GetAdminSecretName() string        { return "" }
func (r *testCommonReconciler) UpdatePassWithFullReconcile() bool { return false }

type testReconcileBuilder struct {
	calls   int
	execute func() error
}

func (b *testReconcileBuilder) Build(ExecutionContext) Executable {
	b.calls++
	return &testReconcileExecutable{execute: b.execute}
}

type testReconcileExecutable struct {
	DefaultExecutable
	execute func() error
}

func (e *testReconcileExecutable) Execute(ExecutionContext) error {
	if e.execute != nil {
		return e.execute()
	}
	return nil
}

func TestReconcileRevertToPreviousSpecAfterFailureRerunsReconcile(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add core v1 to scheme: %v", err)
	}
	if err := batchv1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add batch v1 to scheme: %v", err)
	}

	instance := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "mongodb", Namespace: testNamespace, UID: "test-uid"},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(instance).Build()
	reconciler := &testCommonReconciler{
		instance: instance,
		spec:     map[string]string{"image": "A"},
	}
	var executeErr error
	builder := &testReconcileBuilder{execute: func() error { return executeErr }}

	service := &ReconcileCommonService{
		Client:     fakeClient,
		KubeConfig: &rest.Config{},
		Scheme:     scheme,
		Executor:   DefaultExecutor(),
		Builder:    builder,
		Reconciler: reconciler,
	}
	request := reconcile.Request{NamespacedName: types.NamespacedName{Name: "mongodb", Namespace: testNamespace}}
	reconcileOnce := func() {
		t.Helper()
		if _, err := service.Reconcile(context.Background(), request); err != nil {
			t.Fatalf("Reconcile() error = %v", err)
		}
	}

	// Spec A succeeds and stores hash A.
	reconcileOnce()
	if builder.calls != 1 || reconciler.GetStatus().Type != "Successful" {
		t.Fatalf("spec A: builder calls = %d, status = %+v; want 1, Successful", builder.calls, reconciler.GetStatus())
	}

	// Spec B fails partway; stored hash must remain A.
	reconciler.spec = map[string]string{"image": "B"}
	executeErr = errors.New("step failed")
	reconcileOnce()
	if builder.calls != 2 || reconciler.GetStatus().Type != "Failed" {
		t.Fatalf("spec B failure: builder calls = %d, status = %+v; want 2, Failed", builder.calls, reconciler.GetStatus())
	}

	// Reverting to spec A must still rerun reconcile to repair partial state from B.
	reconciler.spec = map[string]string{"image": "A"}
	executeErr = nil
	reconcileOnce()
	if builder.calls != 3 || reconciler.GetStatus().Type != "Successful" {
		t.Fatalf("revert to spec A: builder calls = %d, status = %+v; want 3, Successful", builder.calls, reconciler.GetStatus())
	}
}
