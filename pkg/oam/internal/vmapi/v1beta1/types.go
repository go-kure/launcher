// Types copied from github.com/VictoriaMetrics/operator/api v0.76.0, operator/v1beta1 (Apache-2.0); see doc.go.

package v1beta1

import (
	"bytes"
	"encoding/json"
	"reflect"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/errors"
)

// APIServerConfig mirrors the operator's type of the same name.
type APIServerConfig struct {
	Host            string         `json:"host"`
	BasicAuth       *BasicAuth     `json:"basicAuth,omitempty"`
	BearerToken     string         `json:"bearerToken,omitempty"`
	BearerTokenFile string         `json:"bearerTokenFile,omitempty"`
	TLSConfig       *TLSConfig     `json:"tlsConfig,omitempty"`
	Authorization   *Authorization `json:"authorization,omitempty"`
}

// AdditionalServiceSpec mirrors the operator's type of the same name.
type AdditionalServiceSpec struct {
	UseAsDefault           bool `json:"useAsDefault,omitempty"`
	EmbeddedObjectMetadata `json:"metadata,omitempty"`
	Spec                   corev1.ServiceSpec `json:"spec"`
}

// ArbitraryFSAccessThroughSMsConfig mirrors the operator's type of the same name.
type ArbitraryFSAccessThroughSMsConfig struct {
	Deny bool `json:"deny,omitempty"`
}

// AttachMetadata mirrors the operator's type of the same name.
type AttachMetadata struct {
	Node      *bool `json:"node,omitempty"`
	Namespace *bool `json:"namespace,omitempty"`
}

// Authorization mirrors the operator's type of the same name.
type Authorization struct {
	Type            string                    `json:"type,omitempty"`
	Credentials     *corev1.SecretKeySelector `json:"credentials,omitempty"`
	CredentialsFile string                    `json:"credentialsFile,omitempty" yaml:"credentials_file,omitempty"`
}

// BasicAuth mirrors the operator's type of the same name.
type BasicAuth struct {
	Username     corev1.SecretKeySelector `json:"username,omitempty"`
	Password     corev1.SecretKeySelector `json:"password,omitempty"`
	PasswordFile string                   `json:"password_file,omitempty" yaml:"password_file,omitempty"`
}

// CommonAppsParams mirrors the operator's type of the same name.
type CommonAppsParams struct {
	Affinity                            *corev1.Affinity                  `json:"affinity,omitempty"`
	Tolerations                         []corev1.Toleration               `json:"tolerations,omitempty"`
	SchedulerName                       string                            `json:"schedulerName,omitempty"`
	RuntimeClassName                    *string                           `json:"runtimeClassName,omitempty"`
	HostAliases                         []corev1.HostAlias                `json:"hostAliases,omitempty"`
	HostAliasesUnderScore               []corev1.HostAlias                `json:"host_aliases,omitempty"`
	PriorityClassName                   string                            `json:"priorityClassName,omitempty"`
	HostNetwork                         bool                              `json:"hostNetwork,omitempty"`
	DNSPolicy                           corev1.DNSPolicy                  `json:"dnsPolicy,omitempty"`
	DNSConfig                           *corev1.PodDNSConfig              `json:"dnsConfig,omitempty"`
	EnableServiceLinks                  *bool                             `json:"enableServiceLinks,omitempty"`
	NodeSelector                        map[string]string                 `json:"nodeSelector,omitempty"`
	SecurityContext                     *SecurityContext                  `json:"securityContext,omitempty"`
	TopologySpreadConstraints           []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty"`
	ImagePullSecrets                    []corev1.LocalObjectReference     `json:"imagePullSecrets,omitempty"`
	ReadinessGates                      []corev1.PodReadinessGate         `json:"readinessGates,omitempty"`
	MinReadySeconds                     int32                             `json:"minReadySeconds,omitempty"`
	ReplicaCount                        *int32                            `json:"replicaCount,omitempty"`
	RevisionHistoryLimitCount           *int32                            `json:"revisionHistoryLimitCount,omitempty"`
	Containers                          []corev1.Container                `json:"containers,omitempty"`
	InitContainers                      []corev1.Container                `json:"initContainers,omitempty"`
	Secrets                             []string                          `json:"secrets,omitempty"`
	ConfigMaps                          []string                          `json:"configMaps,omitempty"`
	Volumes                             []corev1.Volume                   `json:"volumes,omitempty"`
	VolumeMounts                        []corev1.VolumeMount              `json:"volumeMounts,omitempty"`
	ExtraArgs                           map[string]string                 `json:"extraArgs,omitempty"`
	ExtraEnvs                           []corev1.EnvVar                   `json:"extraEnvs,omitempty"`
	Paused                              bool                              `json:"paused,omitempty"`
	DisableAutomountServiceAccountToken bool                              `json:"disableAutomountServiceAccountToken,omitempty"`
	ExtraEnvsFrom                       []corev1.EnvFromSource            `json:"extraEnvsFrom,omitempty"`
	Image                               Image                             `json:"image,omitempty"`
	Resources                           corev1.ResourceRequirements       `json:"resources,omitempty"`
	UseDefaultResources                 *bool                             `json:"useDefaultResources,omitempty"`
	Port                                string                            `json:"port,omitempty"`
	UseStrictSecurity                   *bool                             `json:"useStrictSecurity,omitempty"`
	DisableSelfServiceScrape            *bool                             `json:"disableSelfServiceScrape,omitempty"`
	TerminationGracePeriodSeconds       *int64                            `json:"terminationGracePeriodSeconds,omitempty"`
	PreStopSleepSeconds                 *int32                            `json:"preStopSleepSeconds,omitempty"`
	LivenessProbe                       *corev1.Probe                     `json:"livenessProbe,omitempty"`
	ReadinessProbe                      *corev1.Probe                     `json:"readinessProbe,omitempty"`
	StartupProbe                        *corev1.Probe                     `json:"startupProbe,omitempty"`
}

// CommonConfigReloaderParams mirrors the operator's type of the same name.
type CommonConfigReloaderParams struct {
	UseVMConfigReloader       *bool                       `json:"useVMConfigReloader,omitempty"`
	ConfigReloaderImageTag    string                      `json:"configReloaderImageTag,omitempty"`
	ConfigReloaderImage       string                      `json:"configReloaderImage,omitempty"`
	ConfigReloaderResources   corev1.ResourceRequirements `json:"configReloaderResources,omitempty"`
	ConfigReloaderExtraArgs   map[string]string           `json:"configReloaderExtraArgs,omitempty"`
	ConfigReloadAuthKeySecret *corev1.SecretKeySelector   `json:"configReloadAuthKeySecret,omitempty"`
}

// CommonRelabelParams mirrors the operator's type of the same name.
type CommonRelabelParams struct {
	RelabelConfig       *corev1.ConfigMapKeySelector `json:"relabelConfig,omitempty"`
	InlineRelabelConfig []*RelabelConfig             `json:"inlineRelabelConfig,omitempty"`
}

// CommonScrapeParams mirrors the operator's type of the same name.
type CommonScrapeParams struct {
	GlobalScrapeMetricRelabelConfigs []*RelabelConfig          `json:"globalScrapeMetricRelabelConfigs,omitempty"`
	GlobalScrapeRelabelConfigs       []*RelabelConfig          `json:"globalScrapeRelabelConfigs,omitempty"`
	ScrapeInterval                   string                    `json:"scrapeInterval,omitempty"`
	ScrapeTimeout                    string                    `json:"scrapeTimeout,omitempty"`
	SampleLimit                      int                       `json:"sampleLimit,omitempty"`
	SelectAllByDefault               bool                      `json:"selectAllByDefault,omitempty"`
	ServiceScrapeSelector            *metav1.LabelSelector     `json:"serviceScrapeSelector,omitempty"`
	ServiceScrapeNamespaceSelector   *metav1.LabelSelector     `json:"serviceScrapeNamespaceSelector,omitempty"`
	PodScrapeSelector                *metav1.LabelSelector     `json:"podScrapeSelector,omitempty"`
	PodScrapeNamespaceSelector       *metav1.LabelSelector     `json:"podScrapeNamespaceSelector,omitempty"`
	ProbeSelector                    *metav1.LabelSelector     `json:"probeSelector,omitempty"`
	ProbeNamespaceSelector           *metav1.LabelSelector     `json:"probeNamespaceSelector,omitempty"`
	NodeScrapeSelector               *metav1.LabelSelector     `json:"nodeScrapeSelector,omitempty"`
	NodeScrapeNamespaceSelector      *metav1.LabelSelector     `json:"nodeScrapeNamespaceSelector,omitempty"`
	StaticScrapeSelector             *metav1.LabelSelector     `json:"staticScrapeSelector,omitempty"`
	StaticScrapeNamespaceSelector    *metav1.LabelSelector     `json:"staticScrapeNamespaceSelector,omitempty"`
	ScrapeConfigSelector             *metav1.LabelSelector     `json:"scrapeConfigSelector,omitempty"`
	ScrapeConfigNamespaceSelector    *metav1.LabelSelector     `json:"scrapeConfigNamespaceSelector,omitempty"`
	InlineScrapeConfig               string                    `json:"inlineScrapeConfig,omitempty"`
	AdditionalScrapeConfigs          *corev1.SecretKeySelector `json:"additionalScrapeConfigs,omitempty"`
	ServiceScrapeRelabelTemplate     []*RelabelConfig          `json:"serviceScrapeRelabelTemplate,omitempty"`
	PodScrapeRelabelTemplate         []*RelabelConfig          `json:"podScrapeRelabelTemplate,omitempty"`
	NodeScrapeRelabelTemplate        []*RelabelConfig          `json:"nodeScrapeRelabelTemplate,omitempty"`
	StaticScrapeRelabelTemplate      []*RelabelConfig          `json:"staticScrapeRelabelTemplate,omitempty"`
	ProbeScrapeRelabelTemplate       []*RelabelConfig          `json:"probeScrapeRelabelTemplate,omitempty"`
	ScrapeConfigRelabelTemplate      []*RelabelConfig          `json:"scrapeConfigRelabelTemplate,omitempty"`
	MinScrapeInterval                *string                   `json:"minScrapeInterval,omitempty"`
	ScrapeClasses                    []ScrapeClass             `json:"scrapeClasses,omitempty"`
	MaxScrapeInterval                *string                   `json:"maxScrapeInterval,omitempty"`
	VMAgentExternalLabelName         *string                   `json:"vmAgentExternalLabelName,omitempty"`
	ExternalLabelName                *string                   `json:"externalLabelName,omitempty"`
	ExternalLabels                   map[string]string         `json:"externalLabels,omitempty"`
	IngestOnlyMode                   *bool                     `json:"ingestOnlyMode,omitempty"`
	EnableKubernetesAPISelectors     bool                      `json:"enableKubernetesAPISelectors,omitempty"`
	CommonScrapeSecurityEnforcements `json:",inline,omitempty"`
}

// CommonScrapeSecurityEnforcements mirrors the operator's type of the same name.
type CommonScrapeSecurityEnforcements struct {
	OverrideHonorLabels         bool                              `json:"overrideHonorLabels,omitempty"`
	OverrideHonorTimestamps     bool                              `json:"overrideHonorTimestamps,omitempty"`
	IgnoreNamespaceSelectors    bool                              `json:"ignoreNamespaceSelectors,omitempty"`
	EnforcedNamespaceLabel      string                            `json:"enforcedNamespaceLabel,omitempty"`
	ArbitraryFSAccessThroughSMs ArbitraryFSAccessThroughSMsConfig `json:"arbitraryFSAccessThroughSMs,omitempty"`
}

// ContainerSecurityContext mirrors the operator's type of the same name.
type ContainerSecurityContext struct {
	Privileged               *bool                 `json:"privileged,omitempty"`
	Capabilities             *corev1.Capabilities  `json:"capabilities,omitempty"`
	ReadOnlyRootFilesystem   *bool                 `json:"readOnlyRootFilesystem,omitempty"`
	AllowPrivilegeEscalation *bool                 `json:"allowPrivilegeEscalation,omitempty"`
	ProcMount                *corev1.ProcMountType `json:"procMount,omitempty"`
}

// DownsamplingConfig mirrors the operator's type of the same name.
type DownsamplingConfig struct {
	Rules         []DownsamplingRule `json:"rules,omitempty"`
	DedupInterval string             `json:"dedupInterval,omitempty"`
}

// DownsamplingPeriod mirrors the operator's type of the same name.
type DownsamplingPeriod struct {
	Offset   string `json:"offset"`
	Interval string `json:"interval"`
}

// DownsamplingRule mirrors the operator's type of the same name.
type DownsamplingRule struct {
	Filter  string               `json:"filter,omitempty"`
	Periods []DownsamplingPeriod `json:"periods"`
}

// EmbeddedNetworkPolicy mirrors the operator's type of the same name.
type EmbeddedNetworkPolicy struct {
	Ingress []networkingv1.NetworkPolicyIngressRule `json:"ingress,omitempty"`
	Egress  []networkingv1.NetworkPolicyEgressRule  `json:"egress,omitempty"`
}

// EmbeddedObjectMetadata mirrors the operator's type of the same name.
type EmbeddedObjectMetadata struct {
	Name        string            `json:"name,omitempty" protobuf:"bytes,1,opt,name=name"`
	Labels      map[string]string `json:"labels,omitempty" protobuf:"bytes,11,rep,name=labels"`
	Annotations map[string]string `json:"annotations,omitempty" protobuf:"bytes,12,rep,name=annotations"`
}

// Endpoint mirrors the operator's type of the same name.
type Endpoint struct {
	Port                 string              `json:"port,omitempty"`
	TargetPort           *intstr.IntOrString `json:"targetPort,omitempty"`
	EndpointRelabelings  `json:",inline"`
	EndpointScrapeParams `json:",inline"`
	AttachMetadata       AttachMetadata `json:"attach_metadata,omitempty"`
}

// EndpointAuth mirrors the operator's type of the same name.
type EndpointAuth struct {
	OAuth2            *OAuth2                   `json:"oauth2,omitempty"`
	TLSConfig         *TLSConfig                `json:"tlsConfig,omitempty"`
	BearerTokenFile   string                    `json:"bearerTokenFile,omitempty"`
	BearerTokenSecret *corev1.SecretKeySelector `json:"bearerTokenSecret,omitempty"`
	BasicAuth         *BasicAuth                `json:"basicAuth,omitempty"`
	Authorization     *Authorization            `json:"authorization,omitempty"`
}

// EndpointRelabelings mirrors the operator's type of the same name.
type EndpointRelabelings struct {
	MetricRelabelConfigs []*RelabelConfig `json:"metricRelabelConfigs,omitempty"`
	RelabelConfigs       []*RelabelConfig `json:"relabelConfigs,omitempty"`
}

// EndpointScrapeParams mirrors the operator's type of the same name.
type EndpointScrapeParams struct {
	Path            string              `json:"path,omitempty"`
	Scheme          string              `json:"scheme,omitempty"`
	Params          map[string][]string `json:"params,omitempty"`
	FollowRedirects *bool               `json:"follow_redirects,omitempty"`
	SampleLimit     int                 `json:"sampleLimit,omitempty"`
	SeriesLimit     int                 `json:"seriesLimit,omitempty"`
	Interval        string              `json:"interval,omitempty"`
	ScrapeInterval  string              `json:"scrape_interval,omitempty"`
	ScrapeTimeout   string              `json:"scrapeTimeout,omitempty"`
	ProxyURL        *string             `json:"proxyURL,omitempty"`
	HonorLabels     bool                `json:"honorLabels,omitempty"`
	HonorTimestamps *bool               `json:"honorTimestamps,omitempty"`
	MaxScrapeSize   string              `json:"max_scrape_size,omitempty"`
	VMScrapeParams  *VMScrapeParams     `json:"vm_scrape_params,omitempty"`
	EndpointAuth    `json:",inline"`
}

// Image mirrors the operator's type of the same name.
type Image struct {
	Repository string            `json:"repository,omitempty"`
	Tag        string            `json:"tag,omitempty"`
	PullPolicy corev1.PullPolicy `json:"pullPolicy,omitempty"`
}

// InsertPorts mirrors the operator's type of the same name.
type InsertPorts struct {
	GraphitePort     string `json:"graphitePort,omitempty"`
	InfluxPort       string `json:"influxPort,omitempty"`
	OpenTSDBHTTPPort string `json:"openTSDBHTTPPort,omitempty"`
	OpenTSDBPort     string `json:"openTSDBPort,omitempty"`
}

// License mirrors the operator's type of the same name.
type License struct {
	AcceptEULA     bool                      `json:"acceptEULA,omitempty"`
	Key            *string                   `json:"key,omitempty"`
	KeyRef         *corev1.SecretKeySelector `json:"keyRef,omitempty"`
	ForceOffline   *bool                     `json:"forceOffline,omitempty"`
	ReloadInterval *string                   `json:"reloadInterval,omitempty"`
}

// ManagedObjectsMetadata mirrors the operator's type of the same name.
type ManagedObjectsMetadata struct {
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// NamespaceSelector mirrors the operator's type of the same name.
type NamespaceSelector struct {
	Any        bool     `json:"any,omitempty"`
	MatchNames []string `json:"matchNames,omitempty"`
}

// OAuth2 mirrors the operator's type of the same name.
type OAuth2 struct {
	ClientID         SecretOrConfigMap         `json:"client_id" yaml:"client_id,omitempty"`
	ClientSecret     *corev1.SecretKeySelector `json:"client_secret,omitempty" yaml:"client_secret,omitempty"`
	ClientSecretFile string                    `json:"client_secret_file,omitempty" yaml:"client_secret_file,omitempty"`
	TokenURL         string                    `json:"token_url" yaml:"token_url"`
	Scopes           []string                  `json:"scopes,omitempty"`
	EndpointParams   map[string]string         `json:"endpoint_params,omitempty" yaml:"endpoint_params"`
	ProxyURL         string                    `json:"proxy_url,omitempty"`
	TLSConfig        *TLSConfig                `json:"tls_config,omitempty"`
}

// ProxyClientConfig mirrors the operator's type of the same name.
type ProxyClientConfig struct {
	OAuth2          *OAuth2                   `json:"oauth2,omitempty"`
	BasicAuth       *BasicAuth                `json:"basic_auth,omitempty"`
	BearerToken     *corev1.SecretKeySelector `json:"bearer_token,omitempty"`
	BearerTokenFile string                    `json:"bearer_token_file,omitempty"`
	TLSConfig       *TLSConfig                `json:"tls_config,omitempty"`
	Authorization   *Authorization            `json:"authorization,omitempty"`
}

// RelabelConfig mirrors the operator's type of the same name.
type RelabelConfig struct {
	UnderScoreSourceLabels []string          `json:"source_labels,omitempty" yaml:"source_labels,omitempty"`
	UnderScoreTargetLabel  string            `json:"target_label,omitempty" yaml:"target_label,omitempty"`
	SourceLabels           []string          `json:"sourceLabels,omitempty" yaml:"-"`
	Separator              *string           `json:"separator,omitempty" yaml:"separator,omitempty"`
	TargetLabel            string            `json:"targetLabel,omitempty" yaml:"-"`
	Regex                  StringOrArray     `json:"regex,omitempty" yaml:"regex,omitempty"`
	Modulus                uint64            `json:"modulus,omitempty" yaml:"modulus,omitempty"`
	Replacement            *string           `json:"replacement,omitempty" yaml:"replacement,omitempty"`
	Action                 string            `json:"action,omitempty" yaml:"action,omitempty"`
	If                     StringOrArray     `json:"if,omitempty" yaml:"if,omitempty"`
	Match                  string            `json:"match,omitempty" yaml:"match,omitempty"`
	Labels                 map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
}

func (rc *RelabelConfig) UnmarshalJSON(src []byte) error {
	type rcfg RelabelConfig
	// Stricter than the operator's copy of this method, which reads with
	// json.Unmarshal and so drops a misspelt key: encoding/json applies the
	// strict decoder of the caller (DisallowUnknownFields) to no type that has its
	// own UnmarshalJSON, so the method refuses unknown keys itself, as TLSConfig's
	// does. See doc.go.
	decoder := json.NewDecoder(bytes.NewReader(src))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*rcfg)(rc)); err != nil {
		return errors.Wrap(err, "cannot parse relabelConfig")
	}

	if len(rc.SourceLabels) == 0 && len(rc.UnderScoreSourceLabels) > 0 {
		rc.SourceLabels = append(rc.SourceLabels, rc.UnderScoreSourceLabels...)
	}
	if len(rc.UnderScoreSourceLabels) == 0 && len(rc.SourceLabels) > 0 {
		rc.UnderScoreSourceLabels = append(rc.UnderScoreSourceLabels, rc.SourceLabels...)
	}
	if rc.TargetLabel == "" && rc.UnderScoreTargetLabel != "" {
		rc.TargetLabel = rc.UnderScoreTargetLabel
	}
	if rc.UnderScoreTargetLabel == "" && rc.TargetLabel != "" {
		rc.UnderScoreTargetLabel = rc.TargetLabel
	}
	return nil
}

// RetentionFilter mirrors the operator's type of the same name.
type RetentionFilter struct {
	Filter    string `json:"filter"`
	Retention string `json:"retention"`
}

// RetentionFiltersConfig mirrors the operator's type of the same name.
type RetentionFiltersConfig []RetentionFilter

// ScrapeClass mirrors the operator's type of the same name.
type ScrapeClass struct {
	Name                string `json:"name"`
	Default             *bool  `json:"default,omitempty"`
	EndpointAuth        `json:",inline"`
	EndpointRelabelings `json:",inline"`
	AttachMetadata      *AttachMetadata `json:"attachMetadata,omitempty"`
}

// SecretOrConfigMap mirrors the operator's type of the same name.
type SecretOrConfigMap struct {
	Secret    *corev1.SecretKeySelector    `json:"secret,omitempty"`
	ConfigMap *corev1.ConfigMapKeySelector `json:"configMap,omitempty"`
}

// SecurityContext mirrors the operator's type of the same name.
type SecurityContext struct {
	*corev1.PodSecurityContext `json:",inline"`
	*ContainerSecurityContext  `json:",inline"`
}

// StreamAggrConfig mirrors the operator's type of the same name.
type StreamAggrConfig struct {
	Rules                     []StreamAggrRule             `json:"rules"`
	RuleConfigMap             *corev1.ConfigMapKeySelector `json:"configmap,omitempty"`
	KeepInput                 bool                         `json:"keepInput,omitempty"`
	DropInput                 bool                         `json:"dropInput,omitempty"`
	DedupInterval             string                       `json:"dedupInterval,omitempty"`
	DropInputLabels           []string                     `json:"dropInputLabels,omitempty"`
	IgnoreFirstIntervals      int                          `json:"ignoreFirstIntervals,omitempty"`
	IgnoreFirstSampleInterval string                       `json:"ignoreFirstSampleInterval,omitempty"`
	IgnoreOldSamples          bool                         `json:"ignoreOldSamples,omitempty"`
	EnableWindows             bool                         `json:"enableWindows,omitempty"`
}

// StreamAggrRule mirrors the operator's type of the same name.
type StreamAggrRule struct {
	Match                     StringOrArray   `json:"match,omitempty" yaml:"match,omitempty"`
	Interval                  string          `json:"interval" yaml:"interval"`
	NoAlignFlushToInterval    *bool           `json:"no_align_flush_to_interval,omitempty" yaml:"no_align_flush_to_interval,omitempty"`
	FlushOnShutdown           bool            `json:"flush_on_shutdown,omitempty" yaml:"flush_on_shutdown,omitempty"`
	DedupInterval             string          `json:"dedup_interval,omitempty" yaml:"dedup_interval,omitempty"`
	StalenessInterval         string          `json:"staleness_interval,omitempty" yaml:"staleness_interval,omitempty"`
	Outputs                   []string        `json:"outputs"`
	KeepMetricNames           *bool           `json:"keep_metric_names,omitempty" yaml:"keep_metric_names,omitempty"`
	IgnoreOldSamples          *bool           `json:"ignore_old_samples,omitempty" yaml:"ignore_old_samples,omitempty"`
	By                        []string        `json:"by,omitempty" yaml:"by,omitempty"`
	Without                   []string        `json:"without,omitempty" yaml:"without,omitempty"`
	IgnoreFirstIntervals      *int            `json:"ignore_first_intervals,omitempty" yaml:"ignore_first_intervals,omitempty"`
	IgnoreFirstSampleInterval string          `json:"ignoreFirstSampleInterval,omitempty" yaml:"ignore_first_sample_interval,omitempty"`
	DropInputLabels           *[]string       `json:"drop_input_labels,omitempty" yaml:"drop_input_labels,omitempty"`
	InputRelabelConfigs       []RelabelConfig `json:"input_relabel_configs,omitempty" yaml:"input_relabel_configs,omitempty"`
	OutputRelabelConfigs      []RelabelConfig `json:"output_relabel_configs,omitempty" yaml:"output_relabel_configs,omitempty"`
	EnableWindows             bool            `json:"enable_windows,omitempty" yaml:"enable_windows,omitempty"`
}

// StringOrArray mirrors the operator's type of the same name.
type StringOrArray []string

func (m *StringOrArray) UnmarshalJSON(data []byte) error {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return errors.Wrap(err, "cannot unmarshal match")
	}
	// A null reads as absent. The operator's method goes on to take the kind of
	// the nil value it decoded and panics, so the copy returns first: see doc.go.
	if raw == nil {
		return nil
	}
	rawType := reflect.TypeOf(raw)
	switch rawType.Kind() {
	case reflect.String:
		var match string
		if err := json.Unmarshal(data, &match); err != nil {
			return err
		}
		*m = []string{match}
		return nil
	case reflect.Slice, reflect.Array:
		var match []string
		if err := json.Unmarshal(data, &match); err != nil {
			return err
		}
		*m = match
		return nil
	default:
		return &json.UnmarshalTypeError{Value: string(data), Type: rawType}
	}
}

func (m *StringOrArray) MarshalJSON() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	ms := *m
	switch {
	case len(ms) == 0:
		return json.Marshal("")
	case len(ms) == 1:
		return json.Marshal(ms[0])
	default:
		return json.Marshal([]string(ms))
	}
}

// TLSConfig mirrors the operator's type of the same name.
type TLSConfig struct {
	CAFile             string                    `json:"caFile,omitempty" yaml:"-"`
	CA                 SecretOrConfigMap         `json:"ca,omitempty" yaml:"-"`
	CertFile           string                    `json:"certFile,omitempty" yaml:"cert_file,omitempty"`
	Cert               SecretOrConfigMap         `json:"cert,omitempty" yaml:"-"`
	KeyFile            string                    `json:"keyFile,omitempty" yaml:"key_file,omitempty"`
	KeySecret          *corev1.SecretKeySelector `json:"keySecret,omitempty" yaml:"-"`
	ServerName         string                    `json:"serverName,omitempty" yaml:"server_name,omitempty"`
	InsecureSkipVerify bool                      `json:"insecureSkipVerify,omitempty" yaml:"-"`
}

func (c *TLSConfig) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	type pc TLSConfig
	if err := decoder.Decode((*pc)(c)); err != nil {
		return err
	}

	return nil
}

// VMBackup mirrors the operator's type of the same name.
type VMBackup struct {
	SnapshotCreateURL           string                      `json:"snapshotCreateURL,omitempty"`
	SnapshotDeleteURL           string                      `json:"snapshotDeleteURL,omitempty"`
	Concurrency                 *int32                      `json:"concurrency,omitempty"`
	Destination                 string                      `json:"destination,omitempty"`
	DestinationDisableSuffixAdd bool                        `json:"destinationDisableSuffixAdd,omitempty"`
	CustomS3Endpoint            *string                     `json:"customS3Endpoint,omitempty"`
	CredentialsSecret           *corev1.SecretKeySelector   `json:"credentialsSecret,omitempty"`
	DisableHourly               *bool                       `json:"disableHourly,omitempty"`
	DisableDaily                *bool                       `json:"disableDaily,omitempty"`
	DisableWeekly               *bool                       `json:"disableWeekly,omitempty"`
	DisableMonthly              *bool                       `json:"disableMonthly,omitempty"`
	Image                       Image                       `json:"image,omitempty"`
	Port                        string                      `json:"port,omitempty"`
	LogFormat                   *string                     `json:"logFormat,omitempty"`
	LogLevel                    *string                     `json:"logLevel,omitempty"`
	Resources                   corev1.ResourceRequirements `json:"resources,omitempty"`
	ExtraArgs                   map[string]string           `json:"extraArgs,omitempty"`
	ExtraEnvs                   []corev1.EnvVar             `json:"extraEnvs,omitempty"`
	ExtraEnvsFrom               []corev1.EnvFromSource      `json:"extraEnvsFrom,omitempty"`
	VolumeMounts                []corev1.VolumeMount        `json:"volumeMounts,omitempty"`
	Restore                     *VMRestore                  `json:"restore,omitempty"`
}

// VMRestore mirrors the operator's type of the same name.
type VMRestore struct {
	OnStart *VMRestoreOnStartConfig `json:"onStart,omitempty"`
}

// VMRestoreOnStartConfig mirrors the operator's type of the same name.
type VMRestoreOnStartConfig struct {
	Enabled bool `json:"enabled,omitempty"`
}

// VMScrapeParams mirrors the operator's type of the same name.
type VMScrapeParams struct {
	DisableCompression  *bool              `json:"disable_compression,omitempty"`
	DisableKeepAlive    *bool              `json:"disable_keep_alive,omitempty"`
	DisableStaleMarkers *bool              `json:"no_stale_markers,omitempty"`
	StreamParse         *bool              `json:"stream_parse,omitempty"`
	ScrapeAlignInterval *string            `json:"scrape_align_interval,omitempty"`
	ScrapeOffset        *string            `json:"scrape_offset,omitempty"`
	ProxyClientConfig   *ProxyClientConfig `json:"proxy_client_config,omitempty"`
	Headers             []string           `json:"headers,omitempty"`
}

// VMServiceScrapeSpec mirrors the operator's type of the same name.
type VMServiceScrapeSpec struct {
	DiscoveryRole     string               `json:"discoveryRole,omitempty"`
	JobLabel          string               `json:"jobLabel,omitempty"`
	TargetLabels      []string             `json:"targetLabels,omitempty"`
	PodTargetLabels   []string             `json:"podTargetLabels,omitempty"`
	Endpoints         []Endpoint           `json:"endpoints"`
	Selector          metav1.LabelSelector `json:"selector,omitempty"`
	NamespaceSelector NamespaceSelector    `json:"namespaceSelector,omitempty"`
	SampleLimit       int                  `json:"sampleLimit,omitempty"`
	SeriesLimit       int                  `json:"seriesLimit,omitempty"`
	AttachMetadata    AttachMetadata       `json:"attach_metadata,omitempty"`
	ScrapeClassName   *string              `json:"scrapeClass,omitempty"`
}

// VMSingleSpec mirrors the operator's type of the same name.
type VMSingleSpec struct {
	PodMetadata                *EmbeddedObjectMetadata           `json:"podMetadata,omitempty"`
	ManagedMetadata            *ManagedObjectsMetadata           `json:"managedMetadata,omitempty"`
	LogLevel                   string                            `json:"logLevel,omitempty"`
	LogFormat                  string                            `json:"logFormat,omitempty"`
	StorageDataPath            string                            `json:"storageDataPath,omitempty"`
	Storage                    *corev1.PersistentVolumeClaimSpec `json:"storage,omitempty"`
	StorageMetadata            EmbeddedObjectMetadata            `json:"storageMetadata,omitempty"`
	InsertPorts                *InsertPorts                      `json:"insertPorts,omitempty"`
	RemovePvcAfterDelete       bool                              `json:"removePvcAfterDelete,omitempty"`
	RetentionPeriod            string                            `json:"retentionPeriod,omitempty"`
	VMBackup                   *VMBackup                         `json:"vmBackup,omitempty"`
	License                    *License                          `json:"license,omitempty"`
	ServiceSpec                *AdditionalServiceSpec            `json:"serviceSpec,omitempty"`
	ServiceScrapeSpec          *VMServiceScrapeSpec              `json:"serviceScrapeSpec,omitempty"`
	StreamAggrConfig           *StreamAggrConfig                 `json:"streamAggrConfig,omitempty"`
	Downsampling               *DownsamplingConfig               `json:"downsampling,omitempty"`
	RetentionFilters           *RetentionFiltersConfig           `json:"retentionFilters,omitempty"`
	APIServerConfig            *APIServerConfig                  `json:"apiServerConfig,omitempty"`
	ServiceAccountName         string                            `json:"serviceAccountName,omitempty"`
	UseLegacyNaming            bool                              `json:"useLegacyNaming,omitempty"`
	ComponentVersion           string                            `json:"componentVersion,omitempty"`
	VPA                        *EmbeddedVPA                      `json:"vpa,omitempty"`
	NetworkPolicy              *EmbeddedNetworkPolicy            `json:"networkPolicy,omitempty"`
	CommonRelabelParams        `json:",inline,omitempty"`
	CommonScrapeParams         `json:",inline,omitempty"`
	CommonConfigReloaderParams `json:",inline,omitempty"`
	CommonAppsParams           `json:",inline"`
}
