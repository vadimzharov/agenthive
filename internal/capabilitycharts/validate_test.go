package capabilitycharts

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/release"
)

func TestValidateManifests(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		manifests string
		hooks     []*release.Hook
		wantErr   bool
		contains  string
	}{
		{
			name:      "deployment passes",
			namespace: "hive-test-registry",
			manifests: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: registry
spec:
  replicas: 1
  selector:
    matchLabels:
      app: registry
  template:
    metadata:
      labels:
        app: registry
    spec:
      containers:
        - name: registry
          image: registry:2
`,
			wantErr: false,
		},
		{
			name:      "statefulset passes",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: db
spec:
  replicas: 1
  selector:
    matchLabels:
      app: db
  template:
    metadata:
      labels:
        app: db
    spec:
      containers:
        - name: db
          image: postgres:16
`,
			wantErr: false,
		},
		{
			name:      "service passes",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Service
metadata:
  name: registry
spec:
  type: ClusterIP
  selector:
    app: registry
  ports:
    - port: 5000
`,
			wantErr: false,
		},
		{
			name:      "service type unset passes",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Service
metadata:
  name: registry
spec:
  ports:
    - port: 5000
`,
			wantErr: false,
		},
		{
			name:      "service NodePort refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Service
metadata:
  name: registry
spec:
  type: NodePort
`,
			wantErr:  true,
			contains: "NodePort",
		},
		{
			name:      "service LoadBalancer refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Service
metadata:
  name: registry
spec:
  type: LoadBalancer
`,
			wantErr:  true,
			contains: "LoadBalancer",
		},
		{
			name:      "service ExternalName refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Service
metadata:
  name: registry
spec:
  type: ExternalName
`,
			wantErr:  true,
			contains: "ExternalName",
		},
		{
			name:      "service externalIPs refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Service
metadata:
  name: registry
spec:
  externalIPs: [192.0.2.10]
`,
			wantErr:  true,
			contains: "externalIPs",
		},
		{
			name:      "configmap passes",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: v1
kind: ConfigMap
metadata:
  name: my-config
data:
  key: value
`,
			wantErr: false,
		},
		{
			name:      "secret passes",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: v1
kind: Secret
metadata:
  name: my-secret
type: Opaque
data:
  key: dmFsdWU=
`,
			wantErr: false,
		},
		{
			name:      "pvc passes",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: registry-data
spec:
  accessModes: ["ReadWriteOnce"]
  resources:
    requests:
      storage: 10Gi
`,
			wantErr: false,
		},
		{
			name:      "networkpolicy refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: default-deny
`,
			wantErr:  true,
			contains: "NetworkPolicy",
		},
		{
			name:      "resourcequota refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: ResourceQuota
metadata:
  name: quota
`,
			wantErr:  true,
			contains: "ResourceQuota",
		},
		{
			name:      "limitrange refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: LimitRange
metadata:
  name: limits
`,
			wantErr:  true,
			contains: "LimitRange",
		},
		{
			name:      "endpoints refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Endpoints
metadata:
  name: external
`,
			wantErr:  true,
			contains: "Endpoints",
		},
		{
			name:      "endpointslice refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: discovery.k8s.io/v1
kind: EndpointSlice
metadata:
  name: external
`,
			wantErr:  true,
			contains: "EndpointSlice",
		},
		{
			name:      "referencegrant refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: gateway.networking.k8s.io/v1beta1
kind: ReferenceGrant
metadata:
  name: grant
`,
			wantErr:  true,
			contains: "ReferenceGrant",
		},
		{
			name:      "binding refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Binding
metadata:
  name: binding
`,
			wantErr:  true,
			contains: "Binding",
		},
		{
			name:      "event refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Event
metadata:
  name: event
`,
			wantErr:  true,
			contains: "Event",
		},
		{
			name:      "lease refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: coordination.k8s.io/v1
kind: Lease
metadata:
  name: lease
`,
			wantErr:  true,
			contains: "Lease",
		},
		{
			name:      "podtemplate refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: PodTemplate
metadata:
  name: template
`,
			wantErr:  true,
			contains: "PodTemplate",
		},
		{
			name:      "replicationcontroller refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: ReplicationController
metadata:
  name: controller
`,
			wantErr:  true,
			contains: "ReplicationController",
		},
		{
			name:      "replicaset refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: apps/v1
kind: ReplicaSet
metadata:
  name: replicas
`,
			wantErr:  true,
			contains: "ReplicaSet",
		},
		{
			name:      "daemonset refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: monitoring
spec:
  selector:
    matchLabels:
      app: monitoring
  template:
    metadata:
      labels:
        app: monitoring
    spec:
      containers:
        - name: agent
          image: monitoring:latest
`,
			wantErr:  true,
			contains: "DaemonSet",
		},
		{
			name:      "ingress refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: my-ingress
spec:
  rules:
    - host: example.com
`,
			wantErr:  true,
			contains: "Ingress",
		},
		{
			name:      "httproute refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: my-route
spec:
  parentRefs:
    - name: my-gateway
`,
			wantErr:  true,
			contains: "HTTPRoute",
		},
		{
			name:      "grpcroute refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: gateway.networking.k8s.io/v1
kind: GRPCRoute
metadata:
  name: my-grpc-route
spec:
  parentRefs:
    - name: my-gateway
`,
			wantErr:  true,
			contains: "GRPCRoute",
		},
		{
			name:      "tlsroute refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: gateway.networking.k8s.io/v1alpha2
kind: TLSRoute
metadata:
  name: my-tls-route
spec:
  parentRefs:
    - name: my-gateway
`,
			wantErr:  true,
			contains: "TLSRoute",
		},
		{
			name:      "namespace cluster-scoped refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: v1
kind: Namespace
metadata:
  name: other-ns
`,
			wantErr:  true,
			contains: "Namespace",
		},
		{
			name:      "clusterrole refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: my-cluster-role
rules: []
`,
			wantErr:  true,
			contains: "ClusterRole",
		},
		{
			name:      "clusterrolebinding refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: my-binding
roleRef:
  kind: ClusterRole
  name: my-cluster-role
  apiGroup: rbac.authorization.k8s.io
subjects: []
`,
			wantErr:  true,
			contains: "ClusterRoleBinding",
		},
		{
			name:      "crd refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: my-crd.example.com
spec:
  group: example.com
  versions: []
  scope: Namespaced
`,
			wantErr:  true,
			contains: "CustomResourceDefinition",
		},
		{
			name:      "persistentvolume refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: v1
kind: PersistentVolume
metadata:
  name: my-pv
spec:
  capacity:
    storage: 10Gi
`,
			wantErr:  true,
			contains: "PersistentVolume",
		},
		{
			name:      "storageclass refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata:
  name: my-storage-class
provisioner: kubernetes.io/no-provisioner
`,
			wantErr:  true,
			contains: "StorageClass",
		},
		{
			name:      "priorityclass refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: scheduling.k8s.io/v1
kind: PriorityClass
metadata:
  name: my-priority-class
value: 1000000
globalDefault: false
`,
			wantErr:  true,
			contains: "PriorityClass",
		},
		{
			name:      "role refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: my-role
rules: []
`,
			wantErr:  true,
			contains: "Role",
		},
		{
			name:      "rolebinding refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: my-rolebinding
roleRef:
  kind: ClusterRole
  name: admin
  apiGroup: rbac.authorization.k8s.io
subjects: []
`,
			wantErr:  true,
			contains: "RoleBinding",
		},
		{
			name:      "deployment kind in another group refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: example.com/v1
kind: Deployment
metadata:
  name: custom
`,
			wantErr:  true,
			contains: "Deployment",
		},
		{
			name:      "generateName deployment passes",
			namespace: "hive-test-registry",
			manifests: `apiVersion: apps/v1
kind: Deployment
metadata:
  generateName: registry-
spec:
  selector:
    matchLabels:
      app: registry
  template:
    metadata:
      labels:
        app: registry
    spec:
      containers:
        - name: registry
          image: registry:2
`,
			wantErr: false,
		},
		{
			name:      "generateName unknown kind refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: apps/v1
kind: DaemonSet
metadata:
  generateName: daemon-
`,
			wantErr:  true,
			contains: "DaemonSet",
		},
		{
			name:      "missing apiVersion rejected",
			namespace: "hive-test-registry",
			manifests: `kind: Pod
metadata:
  name: pod
`,
			wantErr:  true,
			contains: "apiVersion",
		},
		{
			name:      "missing kind rejected",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
metadata:
  name: pod
`,
			wantErr:  true,
			contains: "apiVersion and kind",
		},
		{
			name:      "missing name and generateName rejected",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Pod
metadata: {}
`,
			wantErr:  true,
			contains: "name or generateName",
		},
		{
			name:      "wrong namespace refused",
			namespace: "hive-test-registry",
			manifests: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: registry
  namespace: other-ns
spec:
  replicas: 1
  selector:
    matchLabels:
      app: registry
  template:
    metadata:
      labels:
        app: registry
    spec:
      containers:
        - name: registry
          image: registry:2
`,
			wantErr:  true,
			contains: "namespace",
		},
		{
			name:      "hook with daemonset refused",
			namespace: "hive-test-sandbox",
			manifests: `apiVersion: v1
kind: ConfigMap
metadata:
  name: my-config
data:
  key: value
`,
			hooks: []*release.Hook{
				{
					Name: "pre-install",
					Kind: "DaemonSet",
					Manifest: `apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: hook-daemonset
spec:
  selector:
    matchLabels:
      app: hook
  template:
    metadata:
      labels:
        app: hook
    spec:
      containers:
        - name: hook
          image: hook:latest
`,
					Events: []release.HookEvent{release.HookPreInstall},
				},
			},
			wantErr:  true,
			contains: "DaemonSet",
		},
		{
			name:      "empty manifests pass",
			namespace: "hive-test-sandbox",
			manifests: "",
			wantErr:   false,
		},
		{
			name:      "multiple documents pass",
			namespace: "hive-test-registry",
			manifests: `apiVersion: v1
kind: Service
metadata:
  name: registry
spec:
  selector:
    app: registry
  ports:
    - port: 5000
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: registry
spec:
  replicas: 1
  selector:
    matchLabels:
      app: registry
  template:
    metadata:
      labels:
        app: registry
    spec:
      containers:
        - name: registry
          image: registry:2
`,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateManifests(tt.namespace, []byte(tt.manifests), tt.hooks)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tt.contains != "" && !strings.Contains(err.Error(), tt.contains) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.contains)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
