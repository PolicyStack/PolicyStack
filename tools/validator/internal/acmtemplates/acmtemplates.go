// Package acmtemplates evaluates the ACM templates a render escapes past Helm the way ACM does:
// hub templates as the governance-policy-propagator resolves them, then managed templates as the
// config-policy-controller does, against a fake cluster. helm template and POLICY080 see these
// templates only as strings.
package acmtemplates

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/stolostron/go-template-utils/v7/pkg/templates"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	fakediscovery "k8s.io/client-go/discovery/fake"
	fakedynamic "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/klog"
	"sigs.k8s.io/yaml"
)

func init() {
	// go-template-utils logs every failed template in full through klog v1.
	fs := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(fs)
	_ = fs.Set("logtostderr", "false")
	_ = fs.Set("stderrthreshold", "FATAL")
	klog.SetOutput(io.Discard)
}

// kinds the fake discovery client serves: every Kubernetes 1.33 (OpenShift 4.20) built-in kind, the
// OpenShift kinds its API servers serve rather than CRDs, and the CRD kinds stack/ looks up. A
// lookup of any other kind fails with ErrMissingAPIResource, which is how a misspelled kind or
// apiVersion surfaces. A CRD kind an element looks up goes in the element's schemas/ (NewResolver),
// not here. The plural is the one the fake cluster files objects by (meta.UnsafeGuessKindToResource).
var kinds = []struct {
	gv, kind, plural string
	namespaced       bool
}{
	{"v1", "ComponentStatus", "componentstatuses", false},
	{"v1", "ConfigMap", "configmaps", true},
	{"v1", "Endpoints", "endpoints", true},
	{"v1", "Event", "events", true},
	{"v1", "LimitRange", "limitranges", true},
	{"v1", "Namespace", "namespaces", false},
	{"v1", "Node", "nodes", false},
	{"v1", "PersistentVolume", "persistentvolumes", false},
	{"v1", "PersistentVolumeClaim", "persistentvolumeclaims", true},
	{"v1", "Pod", "pods", true},
	{"v1", "PodTemplate", "podtemplates", true},
	{"v1", "ReplicationController", "replicationcontrollers", true},
	{"v1", "ResourceQuota", "resourcequotas", true},
	{"v1", "Secret", "secrets", true},
	{"v1", "Service", "services", true},
	{"v1", "ServiceAccount", "serviceaccounts", true},
	{"addon.open-cluster-management.io/v1alpha1", "ManagedClusterAddOn", "managedclusteraddons", true},
	{"admissionregistration.k8s.io/v1", "MutatingWebhookConfiguration", "mutatingwebhookconfigurations", false},
	{"admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy", "validatingadmissionpolicies", false},
	{"admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding", "validatingadmissionpolicybindings", false},
	{"admissionregistration.k8s.io/v1", "ValidatingWebhookConfiguration", "validatingwebhookconfigurations", false},
	{"agent-install.openshift.io/v1beta1", "Agent", "agents", true},
	{"apiextensions.k8s.io/v1", "CustomResourceDefinition", "customresourcedefinitions", false},
	{"apiregistration.k8s.io/v1", "APIService", "apiservices", false},
	{"apps.openshift.io/v1", "DeploymentConfig", "deploymentconfigs", true},
	{"apps/v1", "ControllerRevision", "controllerrevisions", true},
	{"apps/v1", "DaemonSet", "daemonsets", true},
	{"apps/v1", "Deployment", "deployments", true},
	{"apps/v1", "ReplicaSet", "replicasets", true},
	{"apps/v1", "StatefulSet", "statefulsets", true},
	{"authorization.openshift.io/v1", "ClusterRole", "clusterroles", false},
	{"authorization.openshift.io/v1", "ClusterRoleBinding", "clusterrolebindings", false},
	{"authorization.openshift.io/v1", "Role", "roles", true},
	{"authorization.openshift.io/v1", "RoleBinding", "rolebindings", true},
	{"autoscaling/v1", "HorizontalPodAutoscaler", "horizontalpodautoscalers", true},
	{"autoscaling/v2", "HorizontalPodAutoscaler", "horizontalpodautoscalers", true},
	{"batch/v1", "CronJob", "cronjobs", true},
	{"batch/v1", "Job", "jobs", true},
	{"build.openshift.io/v1", "Build", "builds", true},
	{"build.openshift.io/v1", "BuildConfig", "buildconfigs", true},
	{"cert-manager.io/v1", "Certificate", "certificates", true},
	{"certificates.k8s.io/v1", "CertificateSigningRequest", "certificatesigningrequests", false},
	{"cluster.open-cluster-management.io/v1", "ManagedCluster", "managedclusters", false},
	{"compliance.openshift.io/v1alpha1", "ComplianceCheckResult", "compliancecheckresults", true},
	{"compliance.openshift.io/v1alpha1", "ComplianceRemediation", "complianceremediations", true},
	{"compliance.openshift.io/v1alpha1", "ComplianceScan", "compliancescans", true},
	{"compliance.openshift.io/v1alpha1", "ComplianceSuite", "compliancesuites", true},
	{"config.openshift.io/v1", "ClusterOperator", "clusteroperators", false},
	{"config.openshift.io/v1", "ClusterVersion", "clusterversions", false},
	{"config.openshift.io/v1", "DNS", "dnses", false},
	{"config.openshift.io/v1", "Image", "images", false},
	{"config.openshift.io/v1", "Infrastructure", "infrastructures", false},
	{"config.openshift.io/v1", "Ingress", "ingresses", false},
	{"config.openshift.io/v1", "OAuth", "oauths", false},
	{"coordination.k8s.io/v1", "Lease", "leases", true},
	{"discovery.k8s.io/v1", "EndpointSlice", "endpointslices", true},
	{"events.k8s.io/v1", "Event", "events", true},
	{"flowcontrol.apiserver.k8s.io/v1", "FlowSchema", "flowschemas", false},
	{"flowcontrol.apiserver.k8s.io/v1", "PriorityLevelConfiguration", "prioritylevelconfigurations", false},
	{"hco.kubevirt.io/v1beta1", "HyperConverged", "hyperconvergeds", true},
	{"hive.openshift.io/v1", "ClusterDeployment", "clusterdeployments", true},
	{"hive.openshift.io/v1", "ClusterImageSet", "clusterimagesets", false},
	{"hypershift.openshift.io/v1beta1", "HostedCluster", "hostedclusters", true},
	{"hypershift.openshift.io/v1beta1", "NodePool", "nodepools", true},
	{"image.openshift.io/v1", "Image", "images", false},
	{"image.openshift.io/v1", "ImageStream", "imagestreams", true},
	{"image.openshift.io/v1", "ImageStreamTag", "imagestreamtags", true},
	{"image.openshift.io/v1", "ImageTag", "imagetags", true},
	{"imageregistry.operator.openshift.io/v1", "Config", "configs", false},
	{"infrastructure.opendatahub.io/v1", "HardwareProfile", "hardwareprofiles", true},
	{"kubevirt.io/v1", "VirtualMachineInstance", "virtualmachineinstances", true},
	{"machine.openshift.io/v1beta1", "MachineSet", "machinesets", true},
	{"machineconfiguration.openshift.io/v1", "MachineConfig", "machineconfigs", false},
	{"metal3.io/v1alpha1", "BareMetalHost", "baremetalhosts", true},
	{"metal3.io/v1alpha1", "Provisioning", "provisionings", false},
	{"networking.k8s.io/v1", "IPAddress", "ipaddresses", false},
	{"networking.k8s.io/v1", "Ingress", "ingresses", true},
	{"networking.k8s.io/v1", "IngressClass", "ingressclasses", false},
	{"networking.k8s.io/v1", "NetworkPolicy", "networkpolicies", true},
	{"networking.k8s.io/v1", "ServiceCIDR", "servicecidrs", false},
	{"node.k8s.io/v1", "RuntimeClass", "runtimeclasses", false},
	{"oauth.openshift.io/v1", "OAuthAccessToken", "oauthaccesstokens", false},
	{"oauth.openshift.io/v1", "OAuthAuthorizeToken", "oauthauthorizetokens", false},
	{"oauth.openshift.io/v1", "OAuthClient", "oauthclients", false},
	{"oauth.openshift.io/v1", "OAuthClientAuthorization", "oauthclientauthorizations", false},
	{"oauth.openshift.io/v1", "UserOAuthAccessToken", "useroauthaccesstokens", false},
	{"observability.openshift.io/v1", "ClusterLogForwarder", "clusterlogforwarders", true},
	{"opendatahub.io/v1alpha", "OdhDashboardConfig", "odhdashboardconfigs", true},
	{"operator.open-cluster-management.io/v1", "MultiClusterHub", "multiclusterhubs", true},
	{"operator.openshift.io/v1", "IngressController", "ingresscontrollers", true},
	{"packages.operators.coreos.com/v1", "PackageManifest", "packagemanifests", true},
	{"pipelines.openshift.io/v1alpha1", "GitopsService", "gitopsservices", false},
	{"policy/v1", "PodDisruptionBudget", "poddisruptionbudgets", true},
	{"project.openshift.io/v1", "Project", "projects", false},
	{"quay.redhat.com/v1", "QuayRegistry", "quayregistries", true},
	{"quota.openshift.io/v1", "AppliedClusterResourceQuota", "appliedclusterresourcequotas", true},
	{"rbac.authorization.k8s.io/v1", "ClusterRole", "clusterroles", false},
	{"rbac.authorization.k8s.io/v1", "ClusterRoleBinding", "clusterrolebindings", false},
	{"rbac.authorization.k8s.io/v1", "Role", "roles", true},
	{"rbac.authorization.k8s.io/v1", "RoleBinding", "rolebindings", true},
	{"route.openshift.io/v1", "Route", "routes", true},
	{"scheduling.k8s.io/v1", "PriorityClass", "priorityclasses", false},
	{"siteconfig.open-cluster-management.io/v1alpha1", "ClusterInstance", "clusterinstances", true},
	{"storage.k8s.io/v1", "CSIDriver", "csidrivers", false},
	{"storage.k8s.io/v1", "CSINode", "csinodes", false},
	{"storage.k8s.io/v1", "CSIStorageCapacity", "csistoragecapacities", true},
	{"storage.k8s.io/v1", "StorageClass", "storageclasses", false},
	{"storage.k8s.io/v1", "VolumeAttachment", "volumeattachments", false},
	{"template.openshift.io/v1", "BrokerTemplateInstance", "brokertemplateinstances", false},
	{"template.openshift.io/v1", "Template", "templates", true},
	{"template.openshift.io/v1", "TemplateInstance", "templateinstances", true},
	{"user.openshift.io/v1", "Group", "groups", false},
	{"user.openshift.io/v1", "Identity", "identities", false},
	{"user.openshift.io/v1", "User", "users", false},
}

// hubObjects are operator-owned hub objects that hub templates index into, failing loudly when absent.
var hubObjects = []runtime.Object{
	&unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "route.openshift.io/v1", "kind": "Route",
		"metadata": map[string]any{"name": "central", "namespace": "stackrox"},
		"spec":     map[string]any{"host": "central-stackrox.apps.hub.example"},
	}},
}

// NewResolver returns a resolver over a fake cluster holding objs. Discovery serves kinds, then
// every served version of each CustomResourceDefinition in objs, as an element's schemas/ declares
// them, then the kind of every other object in objs, namespaced when it has a namespace. A kind is
// served under the plural the fake cluster files its objects by, which can differ from a CRD's own.
func NewResolver(cfg templates.Config, objs ...runtime.Object) (*templates.TemplateResolver, error) {
	lists := map[schema.GroupVersionResource]string{}
	byGV := map[string]*metav1.APIResourceList{}
	var resources []*metav1.APIResourceList
	serve := func(gv schema.GroupVersion, kind, plural string, namespaced bool) {
		key := gv.String()
		if byGV[key] == nil {
			byGV[key] = &metav1.APIResourceList{GroupVersion: key}
			resources = append(resources, byGV[key])
		}
		if slices.ContainsFunc(byGV[key].APIResources, func(r metav1.APIResource) bool { return r.Kind == kind }) {
			return
		}
		lists[gv.WithResource(plural)] = kind + "List"
		byGV[key].APIResources = append(byGV[key].APIResources,
			metav1.APIResource{Name: plural, Kind: kind, Namespaced: namespaced, Verbs: []string{"get", "list"}})
	}
	for _, k := range kinds {
		gv, _ := schema.ParseGroupVersion(k.gv)
		serve(gv, k.kind, k.plural, k.namespaced)
	}
	seen := map[string]bool{}
	var instances []crdKindServed
	for _, o := range objs {
		u, ok := o.(*unstructured.Unstructured)
		if !ok {
			continue
		}
		// The fake cluster panics on a duplicate.
		id := objectID(u)
		if seen[id] {
			return nil, fmt.Errorf("%s twice", id)
		}
		seen[id] = true
		if u.GroupVersionKind() != crdKind {
			instances = append(instances, crdKindServed{u.GroupVersionKind(), u.GetNamespace() != ""})
			continue
		}
		served, err := crdKinds(u)
		if err != nil {
			return nil, err
		}
		for _, k := range served {
			plural, _ := meta.UnsafeGuessKindToResource(k.gvk)
			serve(k.gvk.GroupVersion(), k.gvk.Kind, plural.Resource, k.namespaced)
		}
	}
	for _, k := range instances {
		plural, _ := meta.UnsafeGuessKindToResource(k.gvk)
		serve(k.gvk.GroupVersion(), k.gvk.Kind, plural.Resource, k.namespaced)
	}
	dyn := fakedynamic.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), lists, objs...)
	disc := &fakediscovery.FakeDiscovery{Fake: &clienttesting.Fake{Resources: resources}}
	return templates.NewResolverWithClients(dyn, disc, cfg)
}

var crdKind = apiextensionsv1.SchemeGroupVersion.WithKind("CustomResourceDefinition")

type crdKindServed struct {
	gvk        schema.GroupVersionKind
	namespaced bool
}

// crdKinds returns the kind each served version of a CustomResourceDefinition serves.
func crdKinds(u *unstructured.Unstructured) ([]crdKindServed, error) {
	var crd apiextensionsv1.CustomResourceDefinition
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, &crd); err != nil {
		return nil, fmt.Errorf("CustomResourceDefinition %s: %w", u.GetName(), err)
	}
	scope := crd.Spec.Scope
	if crd.Spec.Group == "" || crd.Spec.Names.Kind == "" || scope != apiextensionsv1.NamespaceScoped && scope != apiextensionsv1.ClusterScoped {
		return nil, fmt.Errorf("CustomResourceDefinition %s: needs spec.group, spec.names.kind and spec.scope Namespaced or Cluster", u.GetName())
	}
	var out []crdKindServed
	for _, v := range crd.Spec.Versions {
		if v.Served {
			out = append(out, crdKindServed{schema.GroupVersionKind{Group: crd.Spec.Group, Version: v.Name, Kind: crd.Spec.Names.Kind}, scope == apiextensionsv1.NamespaceScoped})
		}
	}
	return out, nil
}

// objectID names an object by kind, apiVersion, namespace and name.
func objectID(u *unstructured.Unstructured) string {
	name := u.GetName()
	if ns := u.GetNamespace(); ns != "" {
		name = ns + "/" + name
	}
	return fmt.Sprintf("%s %s %s", u.GetKind(), u.GetAPIVersion(), name)
}

// Merge returns objs plus each object of base objs does not hold, as LoadObjects returned them.
func Merge(base, objs []runtime.Object) []runtime.Object {
	held := map[string]bool{}
	for _, o := range objs {
		held[objectID(o.(*unstructured.Unstructured))] = true
	}
	out := slices.Clip(objs)
	for _, o := range base {
		if !held[objectID(o.(*unstructured.Unstructured))] {
			out = append(out, o)
		}
	}
	return out
}

// LoadObjects reads every object in path, a .yaml file or a directory of them, as a fake cluster
// holds them: each needs apiVersion, kind and metadata.name, and appears once. A kind: List
// contributes its items, as oc get -o yaml prints them. A missing directory holds none.
func LoadObjects(path string) ([]runtime.Object, error) {
	files, err := filepath.Glob(filepath.Join(path, "*.yaml"))
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		files = []string{path}
	}
	var out []runtime.Object
	seen := map[string]bool{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
		for {
			var o map[string]any
			if err := dec.Decode(&o); err == io.EOF {
				break
			} else if err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			if o == nil {
				continue
			}
			docs := []any{o}
			if o["kind"] == "List" {
				docs, _ = o["items"].([]any)
			}
			for _, d := range docs {
				m, _ := d.(map[string]any)
				u := &unstructured.Unstructured{Object: m}
				if _, err := schema.ParseGroupVersion(u.GetAPIVersion()); err != nil || u.GetAPIVersion() == "" || u.GetKind() == "" || u.GetName() == "" {
					return nil, fmt.Errorf("%s: an object without a valid apiVersion, kind or metadata.name", f)
				}
				id := objectID(u)
				if seen[id] {
					return nil, fmt.Errorf("%s: %s twice", f, id)
				}
				seen[id] = true
				out = append(out, u)
			}
		}
	}
	return out, nil
}

// LoadSchemas is LoadObjects for an element's schemas/, which holds only v1
// CustomResourceDefinitions declaring the kinds the element looks up.
func LoadSchemas(dir string) ([]runtime.Object, error) {
	objs, err := LoadObjects(dir)
	if err != nil {
		return nil, err
	}
	for _, o := range objs {
		u := o.(*unstructured.Unstructured)
		if u.GroupVersionKind() != crdKind {
			return nil, fmt.Errorf("%s: not an apiextensions.k8s.io/v1 CustomResourceDefinition", objectID(u))
		}
		if _, err := crdKinds(u); err != nil {
			return nil, err
		}
	}
	return objs, nil
}

// Failure is a template ACM would fail to resolve, or whose output it would enforce broken.
type Failure struct {
	ConfigPolicy string // metadata.name of the ConfigurationPolicy
	// Template indexes object-templates, or is -1 for object-templates-raw and the hub pass.
	Template int
	Hub      bool
	Err      string
}

// Stub key material: the propagator encrypts fromSecret output with a per-cluster AES key.
var (
	aesKey = make([]byte, 32)
	aesIV  = make([]byte, 16)
)

// hubContext is the propagator's template context.
type hubContext struct {
	ManagedClusterName   string
	ManagedClusterLabels map[string]string
	PolicyMetadata       map[string]any
}

type policy struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name        string            `json:"name"`
		Namespace   string            `json:"namespace"`
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		HubTemplateOptions struct {
			ServiceAccountName string `json:"serviceAccountName"`
		} `json:"hubTemplateOptions"`
		PolicyTemplates []struct {
			ObjectDefinition json.RawMessage `json:"objectDefinition"`
		} `json:"policy-templates"`
	} `json:"spec"`
}

type configPolicy struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name        string            `json:"name"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		NamespaceSelector json.RawMessage `json:"namespaceSelector"`
		Raw               string          `json:"object-templates-raw"`
		ObjectTemplates   []struct {
			ComplianceType   string          `json:"complianceType"`
			ObjectSelector   json.RawMessage `json:"objectSelector"`
			ObjectDefinition json.RawMessage `json:"objectDefinition"`
		} `json:"object-templates"`
	} `json:"spec"`
}

const disableTemplates = "policy.open-cluster-management.io/disable-templates"

// hubTemplate matches a hub template, which a missing hub object leaves unresolved.
var hubTemplate = regexp.MustCompile(`(?s)\{\{hub.*?hub\}\}`)

// Object is an object a ConfigurationPolicy applies, its ACM templates resolved.
type Object struct {
	ConfigPolicy   string // metadata.name of the ConfigurationPolicy
	ComplianceType string
	Definition     json.RawMessage
	// Missing reports a template that looks up an object the fake cluster lacks. Definition is then
	// as rendered, or nil for object-templates-raw.
	Missing bool
	// Skipped reports an object-templates entry skipObject dropped. Definition is then as rendered.
	Skipped bool
}

// ConfigPolicies returns the metadata.name of every ConfigurationPolicy Resolve reads in rendered, the
// Policies Helm rendered for a cluster, as rendered: a name with a hub template keeps it.
func ConfigPolicies(rendered []byte) ([]string, error) {
	var names []string
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(rendered), 4096)
	for {
		var p policy
		if err := dec.Decode(&p); err == io.EOF {
			return names, nil
		} else if err != nil {
			return nil, err
		}
		if disabled, _ := strconv.ParseBool(p.Metadata.Annotations[disableTemplates]); p.Kind != "Policy" || disabled {
			continue
		}
		for _, pt := range p.Spec.PolicyTemplates {
			var cp configPolicy
			if json.Unmarshal(pt.ObjectDefinition, &cp) == nil && cp.Kind == "ConfigurationPolicy" {
				names = append(names, cp.Metadata.Name)
			}
		}
	}
}

// Evaluate resolves every templated ConfigurationPolicy in rendered, the Policies Helm rendered for
// cluster, against a fake cluster holding live plus hubObjects on the hub. A missing object is not a
// failure: lookups of objects that other policies or operators create are normal on a real
// cluster, so evaluation stops there.
func Evaluate(rendered []byte, cluster string, live ...runtime.Object) ([]Failure, error) {
	_, out, err := Resolve(rendered, cluster, live...)
	return out, err
}

// Resolve is Evaluate that also returns the objects every ConfigurationPolicy in rendered applies,
// as ACM resolves them, and those skipObject drops. An object template that fails is left out. live
// seeds the managed cluster, and the CustomResourceDefinitions in it, an element's schemas/, declare
// their kinds on the hub too.
func Resolve(rendered []byte, cluster string, live ...runtime.Object) ([]Object, []Failure, error) {
	return ResolveWithObjects(rendered, cluster, live, nil)
}

// ResolveWithObjects is Resolve on a managed cluster that also holds seed (--objects), whose objects
// win over schemas. Only the CustomResourceDefinitions in schemas reach the hub: seed comes from the
// managed cluster.
func ResolveWithObjects(rendered []byte, cluster string, schemas, seed []runtime.Object) ([]Object, []Failure, error) {
	hubObjs := slices.Clone(hubObjects)
	for _, o := range schemas {
		if o.GetObjectKind().GroupVersionKind() == crdKind {
			hubObjs = append(hubObjs, o)
		}
	}
	hub, err := NewResolver(templates.Config{AdditionalIndentation: 8, DisabledFunctions: []string{}, StartDelim: "{{hub", StopDelim: "hub}}"}, hubObjs...)
	if err != nil {
		return nil, nil, err
	}
	managed, err := NewResolver(templates.Config{}, Merge(schemas, seed)...)
	if err != nil {
		return nil, nil, err
	}
	var objects []Object
	var out []Failure
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(rendered), 4096)
	for {
		var p policy
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, nil, err
		}
		if disabled, _ := strconv.ParseBool(p.Metadata.Annotations[disableTemplates]); p.Kind != "Policy" || disabled {
			continue
		}
		for _, pt := range p.Spec.PolicyTemplates {
			od := []byte(pt.ObjectDefinition)
			var cp configPolicy
			if json.Unmarshal(od, &cp) != nil || cp.Kind != "ConfigurationPolicy" {
				continue
			}
			// The annotation stops only the config-policy-controller, the propagator ignores it.
			managedDisabled, _ := strconv.ParseBool(cp.Metadata.Annotations[disableTemplates])
			fail := func(i int, hub bool, err string) {
				out = append(out, Failure{ConfigPolicy: cp.Metadata.Name, Template: i, Hub: hub, Err: err})
			}
			apply := func(complianceType string, od json.RawMessage) {
				objects = append(objects, Object{ConfigPolicy: cp.Metadata.Name, ComplianceType: complianceType, Definition: od})
			}
			missing := func(complianceType string, od json.RawMessage) {
				objects = append(objects, Object{ConfigPolicy: cp.Metadata.Name, ComplianceType: complianceType, Definition: od, Missing: true})
			}

			// The propagator, per policy-template, with lookups restricted to the policy namespace
			// unless a ServiceAccount resolves them.
			var managedOpts templates.ResolveOptions
			if templates.HasTemplate(od, "{{hub", false) {
				opts := &templates.ResolveOptions{}
				if p.Spec.HubTemplateOptions.ServiceAccountName == "" {
					opts.LookupNamespace = p.Metadata.Namespace
					opts.ClusterScopedAllowList = []templates.ClusterScopedObjectIdentifier{
						{Group: "cluster.open-cluster-management.io", Kind: "ManagedCluster", Name: cluster}}
				}
				if templates.UsesEncryption(od, "{{hub", "hub}}") {
					opts.EncryptionConfig = templates.EncryptionConfig{EncryptionEnabled: true, AESKey: aesKey, InitializationVector: aesIV}
					managedOpts.EncryptionConfig = templates.EncryptionConfig{DecryptionEnabled: true, AESKey: aesKey, InitializationVector: aesIV}
				}
				ctx := hubContext{cluster, map[string]string{"name": cluster}, map[string]any{
					"name": p.Metadata.Name, "namespace": p.Metadata.Namespace,
					"labels": p.Metadata.Labels, "annotations": p.Metadata.Annotations}}
				res, err := hub.ResolveTemplate(od, ctx, opts)
				switch {
				case apierrors.IsNotFound(err):
					// Stand in for the missing object so the managed templates are still checked.
					res.ResolvedJSON = hubTemplate.ReplaceAll(od, []byte("hub"))
				case err != nil:
					fail(-1, true, lookupErr(err))
					continue
				}
				cp = configPolicy{}
				if err := json.Unmarshal(res.ResolvedJSON, &cp); err != nil {
					fail(-1, true, err.Error())
					continue
				}
			}
			// The config-policy-controller: object-templates-raw whole, with no context.
			if raw := []byte(cp.Spec.Raw); len(bytes.TrimSpace(raw)) > 0 {
				var ots []struct {
					ComplianceType   string          `json:"complianceType"`
					ObjectDefinition json.RawMessage `json:"objectDefinition"`
				}
				if managedDisabled || !templates.HasTemplate(raw, "", true) {
					if err := yaml.Unmarshal(raw, &ots); err == nil {
						for _, ot := range ots {
							apply(ot.ComplianceType, ot.ObjectDefinition)
						}
					}
					continue
				}
				opts := managedOpts
				opts.InputIsYAML = true
				res, err := managed.ResolveTemplate(raw, nil, &opts)
				if apierrors.IsNotFound(err) {
					missing("", nil)
					continue
				} else if err != nil {
					fail(-1, false, lookupErr(err))
					continue
				}
				if err := json.Unmarshal(res.ResolvedJSON, &ots); err != nil {
					fail(-1, false, "resolves to something other than a list of object templates")
					continue
				}
				for _, ot := range ots {
					if msg := checkObject(ot.ObjectDefinition); ot.ComplianceType == "" || msg != "" {
						fail(-1, false, cmp.Or(msg, "resolves to an object template without complianceType"))
						break
					}
					apply(ot.ComplianceType, ot.ObjectDefinition)
				}
				continue
			}

			// Each object-templates entry separately, with skipObject.
			for i, ot := range cp.Spec.ObjectTemplates {
				if managedDisabled || !templates.HasTemplate(ot.ObjectDefinition, "", true) {
					apply(ot.ComplianceType, ot.ObjectDefinition)
					continue
				}
				skipped := false
				opts := managedOpts
				opts.CustomFunctions = map[string]any{"skipObject": func(skips ...any) (string, error) {
					switch {
					case len(skips) == 0:
						skipped = true
					case len(skips) == 1:
						skip, ok := skips[0].(bool)
						if !ok {
							return "", fmt.Errorf("expected boolean but received '%v'", skips[0])
						}
						skipped = skipped || skip
					default:
						return "", fmt.Errorf("expected one optional boolean argument but received %d arguments", len(skips))
					}
					return "", nil
				}}
				ctx := objectContext(ot.ObjectDefinition, len(ot.ObjectSelector) > 0, len(cp.Spec.NamespaceSelector) > 0)
				res, err := managed.ResolveTemplate(ot.ObjectDefinition, ctx, &opts)
				switch {
				case skipped:
					objects = append(objects, Object{ConfigPolicy: cp.Metadata.Name, ComplianceType: ot.ComplianceType, Definition: ot.ObjectDefinition, Skipped: true})
				case apierrors.IsNotFound(err):
					missing(ot.ComplianceType, ot.ObjectDefinition)
				case err != nil:
					fail(i, false, lookupErr(err))
				case err == nil:
					if msg := checkObject(res.ResolvedJSON); msg != "" {
						fail(i, false, msg)
					} else {
						apply(ot.ComplianceType, res.ResolvedJSON)
					}
				}
			}
		}
	}
	return objects, out, nil
}

// objectContext is the config-policy-controller's context for an object-templates entry whose
// object does not exist yet (getTemplateContext). A templated name or namespace counts as unset, and
// a selector stands in for one.
func objectContext(od json.RawMessage, objectSelector, namespaceSelector bool) any {
	var o struct {
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
	}
	_ = json.Unmarshal(od, &o)
	name, ns := o.Metadata.Name, o.Metadata.Namespace
	if templates.HasTemplate([]byte(name), "", true) {
		name = ""
	}
	if templates.HasTemplate([]byte(ns), "", true) {
		ns = ""
	}
	if name == "" && objectSelector {
		name = "selected"
	}
	if ns == "" && namespaceSelector {
		ns = "selected"
	}
	obj := map[string]any{}
	switch {
	case name != "" && ns != "":
		return struct {
			Object          map[string]any
			ObjectNamespace string
			ObjectName      string
		}{obj, ns, name}
	case name != "":
		return struct {
			Object     map[string]any
			ObjectName string
		}{obj, name}
	case ns != "":
		return struct{ ObjectNamespace string }{ns}
	}
	return struct{}{}
}

// noValue is what text/template prints for a missing map key, plain or JSON-escaped.
var noValue = regexp.MustCompile(`(<|\\u003c)no value(>|\\u003e)`)

// checkObject reports a resolved objectDefinition ACM could not apply as intended.
func checkObject(od json.RawMessage) string {
	var o struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
	}
	switch {
	case json.Unmarshal(od, &o) != nil || o.APIVersion == "" || o.Kind == "":
		return "resolves to an object without apiVersion or kind"
	case noValue.Match(od):
		return "resolves to <no value>: a field the template reads is missing"
	}
	return ""
}

// lookupErr is short(err), pointing a kind the fake cluster does not serve at the element's schemas/.
func lookupErr(err error) string {
	if errors.Is(err, templates.ErrMissingAPIResource) {
		return short(err) + ": a kind an element looks up and the validator does not know goes in the element's schemas/ (https://policystk.io/develop/elements/#schemas)"
	}
	return short(err)
}

// tmplPrefix is text/template's location prefix, which points into the rendered template.
var tmplPrefix = regexp.MustCompile(`template: tmpl:\d+(:\d+)?: (executing "tmpl" )?`)

// short drops the whole-template text go-template-utils wraps around an error.
func short(err error) string {
	if u := errors.Unwrap(err); u != nil && strings.HasPrefix(err.Error(), "failed to ") {
		err = u
	}
	return tmplPrefix.ReplaceAllString(err.Error(), "")
}
