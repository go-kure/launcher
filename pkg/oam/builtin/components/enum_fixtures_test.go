package components_test

import (
	"maps"
	"slices"
)

// enumFixtures holds, per component type, properties its handler builds from, for
// the types that build from none or from less than the fields the enum tests set.
// TestKindEnums_EmptyStringMatchesTheHandler fails on a row that does not build.
var enumFixtures = map[string]func() map[string]any{
	"alertmanager": func() map[string]any {
		return map[string]any{"topologySpreadConstraints": enumSpread()}
	},
	"artifactgenerator": artifactGeneratorMinimal,
	"bucket": func() map[string]any {
		return map[string]any{"bucketName": "b", "endpoint": "s3.example.com", "sts": map[string]any{"endpoint": "https://sts.example.com", "provider": "ldap"}}
	},
	"cilium-bgppeerconfig": func() map[string]any {
		return map[string]any{"families": []any{map[string]any{"afi": "ipv4", "safi": "unicast"}}}
	},
	"clusterexternalsecret": func() map[string]any {
		return map[string]any{"externalSecretSpec": map[string]any{
			"secretStoreRef": map[string]any{"name": "store"},
			"data":           []any{map[string]any{"secretKey": "k", "remoteRef": map[string]any{"key": "r"}}},
			"syncWindows":    map[string]any{"kind": "allow", "windows": []any{map[string]any{"schedule": "0 3 * * *", "duration": "1h"}}},
		}}
	},
	"cnpg-cluster": func() map[string]any {
		return map[string]any{"topologySpreadConstraints": enumSpread()}
	},
	"cnpg-clusterimagecatalog": enumImageCatalog,
	"cnpg-imagecatalog":        enumImageCatalog,
	"cnpg-objectstore": func() map[string]any {
		return map[string]any{"configuration": map[string]any{"destinationPath": "s3://bucket/path"}}
	},
	"externalsecret": func() map[string]any {
		return map[string]any{
			"secretStoreRef": map[string]any{"name": "store"},
			"data":           []any{map[string]any{"secretKey": "k", "remoteRef": map[string]any{"key": "r"}}},
			"syncWindows":    map[string]any{"kind": "allow", "windows": []any{map[string]any{"schedule": "0 3 * * *", "duration": "1h"}}},
		}
	},
	"horizontalpodautoscaler": func() map[string]any {
		return map[string]any{"scaleTargetRef": map[string]any{"kind": "Deployment", "name": "x"}, "maxReplicas": 2}
	},
	"mariadb": func() map[string]any {
		// A list each: the tests write into the first element of one.
		return map[string]any{
			"topologySpreadConstraints": enumSpread(),
			"initContainers":            []any{map[string]any{"image": "example.com/app:1.0.0"}},
			"sidecarContainers":         []any{map[string]any{"image": "example.com/app:1.0.0"}},
		}
	},
	"mutatingadmissionpolicybinding": func() map[string]any {
		return map[string]any{"policyName": "p", "paramRef": enumParamRef()}
	},
	"mutatingwebhookconfiguration":   enumWebhooks,
	"validatingwebhookconfiguration": enumWebhooks,
	"prometheus": func() map[string]any {
		return map[string]any{
			"topologySpreadConstraints": enumSpread(),
			"remoteWrite":               []any{map[string]any{"url": "http://example.com/write"}},
			"excludedFromEnforcement":   enumExcluded(),
			"scrapeClasses":             []any{map[string]any{"name": "c"}},
			"tracingConfig":             map[string]any{"endpoint": "example.com:4317"},
		}
	},
	"thanosruler": func() map[string]any {
		return map[string]any{
			"topologySpreadConstraints": enumSpread(),
			"remoteWrite":               []any{map[string]any{"url": "http://example.com/write"}},
			"excludedFromEnforcement":   enumExcluded(),
		}
	},
	"vl-distributed": enumZones,
	"vm-distributed": enumZones,
	"certificate":    certificateMinimal,
	"cilium-localredirectpolicy": func() map[string]any {
		return map[string]any{
			"redirectFrontend": redirectAddress(),
			"redirectBackend": map[string]any{
				"localEndpointSelector": map[string]any{"matchLabels": map[string]any{"app": "x"}},
				"toPorts":               []any{map[string]any{"port": "53", "protocol": "UDP"}},
			},
		}
	},
	"cilium-bgpadvertisement": func() map[string]any {
		return map[string]any{"advertisements": []any{map[string]any{"advertisementType": "PodCIDR"}}}
	},
	"cilium-bgpclusterconfig": func() map[string]any {
		return map[string]any{"bgpInstances": []any{map[string]any{"name": "main"}}}
	},
	"cilium-egressgatewaypolicy": func() map[string]any {
		return map[string]any{
			"selectors":        []any{map[string]any{"podSelector": map[string]any{}}},
			"destinationCIDRs": []any{"0.0.0.0/0"},
			"egressGateway":    map[string]any{"nodeSelector": map[string]any{}},
		}
	},
	"cilium-clusterwidenetworkpolicy": ciliumPolicyMinimal,
	"cilium-networkpolicy":            ciliumPolicyMinimal,
	"backendtlspolicy":                backendTLSPolicyMinimal,
	"listenerset":                     func() map[string]any { return listenerSetWith(gatewayListener()) },
	"cnpg-backup":                     cnpgBackupFull,
	"cnpg-database":                   minimalDatabase,
	// A role takes a client certificate only when it may log in.
	"cnpg-databaserole": func() map[string]any {
		props := cnpgDatabaseRoleMinimal()
		props["login"] = true
		return props
	},
	"cnpg-pooler":          enumPooler,
	"cnpg-publication":     cnpgPublicationFull,
	"cnpg-scheduledbackup": cnpgScheduledBackupFull,
	"cnpg-subscription":    cnpgSubscriptionMinimal,
	"cronjob": func() map[string]any {
		return map[string]any{"schedule": "0 3 * * *", "jobTemplate": map[string]any{"spec": enumJob()}}
	},
	"endpointslice": func() map[string]any {
		return map[string]any{"addressType": "IPv4"}
	},
	"fluxcd-provider":          fluxProviderMinimal,
	"imagepolicy":              imagePolicyMinimal,
	"imagerepository":          imageRepositoryMinimal,
	"mariadb-backup":           enumMariadbBackup,
	"mariadb-restore":          enumMariadbRestore,
	"mariadb-sqljob":           enumMariadbSQLJob,
	"resourcesetinputprovider": resourceSetInputProviderMinimal,
	"clustersecretstore":       enumSecretStore,
	"secretstore":              enumSecretStore,
	"daemonset":                enumWorkload,
	"deployment":               enumWorkload,
	"podtemplate":              enumTemplateOnly,
	"replicaset":               enumWorkload,
	"replicationcontroller":    enumTemplateOnly,
	"fluxcd-alert":             fluxAlertMinimal,
	"fluxcd-kustomization": func() map[string]any {
		return map[string]any{"sourceRef": map[string]any{"kind": "GitRepository", "name": "repo"}}
	},
	"fluxcd-receiver": fluxReceiverMinimal,
	"gateway":         gatewayMinimal,
	"gitrepository": func() map[string]any {
		return map[string]any{"url": "https://example.com/repo.git", "verify": map[string]any{"secretRef": map[string]any{"name": "keys"}}}
	},
	"grpcroute": gatewayRouteMinimal,
	"helmchart": func() map[string]any {
		return map[string]any{"chart": "podinfo", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "repo"}}
	},
	"helmrelease": func() map[string]any {
		return map[string]any{
			"chartRef":   map[string]any{"kind": "OCIRepository", "name": "repo"},
			"valuesFrom": []any{map[string]any{"kind": "ConfigMap", "name": "values"}},
		}
	},
	"helmrepository": enumSourceURL("https://example.com/charts"),
	"helmtemplate": func() map[string]any {
		return map[string]any{"source": map[string]any{"url": "https://example.com/charts"}, "chart": "podinfo", "version": "6.0.0"}
	},
	"manifests": func() map[string]any {
		return map[string]any{"inline": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n"}
	},
	"service": func() map[string]any {
		return map[string]any{"ports": []any{map[string]any{"port": 80}}}
	},
	"imageupdateautomation": imageUpdateAutomationMinimal,
	"job":                   enumJob,
	"mariadb-physicalbackup": func() map[string]any {
		return map[string]any{
			"mariaDbRef": map[string]any{"name": "db"},
			"storage":    map[string]any{"volume": map[string]any{"emptyDir": map[string]any{}}},
		}
	},
	"garage-bucket": func() map[string]any { return map[string]any{"clusterRef": map[string]any{"name": "garage"}} },
	"garage-key":    func() map[string]any { return map[string]any{"clusterRef": map[string]any{"name": "garage"}} },
	"metallb-bgppeer": func() map[string]any {
		return map[string]any{"myASN": 64500, "peerASN": 64501, "peerAddress": "192.0.2.1"}
	},
	"mutatingadmissionpolicy": mutatingAdmissionPolicyFull,
	"ocirepository":           enumSourceURL("oci://example.com/repo"),
	"pod": func() map[string]any {
		return map[string]any{"containers": []any{enumContainer()}, "initContainers": []any{enumInitContainer()}}
	},
	"podmonitor": func() map[string]any {
		return map[string]any{"selector": map[string]any{}}
	},
	"prometheus-probe": probeProperties,
	"servicemonitor": func() map[string]any {
		return map[string]any{"selector": map[string]any{}, "endpoints": []any{}}
	},
	"role-deployment": func() map[string]any {
		return map[string]any{"image": "example.com/app:1.0.0"}
	},
	"statefulset": enumWorkload,
	"runtimeclass": func() map[string]any {
		return map[string]any{"handler": "runc"}
	},
	"storageclass": func() map[string]any {
		return map[string]any{"provisioner": "example.com/disk"}
	},
	"tcproute":                         gatewayRouteMinimal,
	"tlsroute":                         tlsRouteMinimal,
	"udproute":                         gatewayRouteMinimal,
	"validatingadmissionpolicy":        validatingAdmissionPolicyFull,
	"validatingadmissionpolicybinding": enumBinding,
	"vl-agent":                         enumRemoteWrite,
	"vm-agent":                         enumRemoteWrite,
	"vm-alert": func() map[string]any {
		return map[string]any{"datasource": map[string]any{"url": "http://example.com:8428"}}
	},
	"vm-anomaly": func() map[string]any {
		return map[string]any{
			"reader": map[string]any{"datasourceURL": "http://example.com:8428", "samplingPeriod": "1m"},
			"writer": map[string]any{"datasourceURL": "http://example.com:8428"},
		}
	},
	"vt-agent": enumRemoteWrite,
}

// init adds to those rows the list items the nested enum fields sit in, each
// complete enough to build: without one, a refusal of "" cannot be told from a
// refusal of the item.
func init() {
	operator := []string{"alertmanager", "prometheus", "thanosruler"}
	victoria := []string{
		"vl-agent", "vl-single", "vm-agent", "vm-alert", "vm-alertmanager",
		"vm-anomaly", "vm-auth", "vm-single", "vt-agent", "vt-single",
	}
	for _, kind := range operator {
		enumAlso(kind, func() map[string]any {
			return map[string]any{
				"containers":     []any{map[string]any{"name": "c", "image": "example.com/app:1.0.0"}},
				"initContainers": []any{map[string]any{"name": "i", "image": "example.com/app:1.0.0"}},
			}
		})
	}
	for _, kind := range slices.Concat(operator, victoria) {
		enumAlso(kind, func() map[string]any {
			return map[string]any{"volumeMounts": []any{map[string]any{"name": "v", "mountPath": "/v"}}}
		})
	}
	enumAlso("cnpg-database", func() map[string]any {
		named := func() []any { return []any{map[string]any{"name": "n"}} }
		return map[string]any{
			"extensions": named(),
			"schemas":    named(),
			"fdws":       named(),
			"servers":    []any{map[string]any{"name": "s", "fdw": "n"}},
		}
	})
}

// enumAlso adds extra to the properties of the enumFixtures row of kind.
func enumAlso(kind string, extra func() map[string]any) {
	base := enumFixtures[kind]
	enumFixtures[kind] = func() map[string]any {
		props := map[string]any{}
		if base != nil {
			maps.Copy(props, base())
		}
		maps.Copy(props, extra())
		return props
	}
}

// enumBranches holds, per "<component>.<path>", a second set of properties for
// a field whose handler accepts "" only beside some other property.
var enumBranches = map[string]func() map[string]any{
	// chart and chartRef exclude each other.
	"helmrelease.chart.kind": func() map[string]any {
		return map[string]any{"chart": map[string]any{"spec": map[string]any{
			"chart": "podinfo", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "repo"},
		}}}
	},
	// A resource that names its apiVersion needs no default version for its kind.
	"fluxcd-receiver.resources[].kind": func() map[string]any {
		props := fluxReceiverMinimal()
		props["resources"] = []any{map[string]any{"apiVersion": "v1", "kind": "GitRepository", "name": "x"}}
		return props
	},
	// A point in time recovery returns before the operator derives a content type.
	"mariadb.bootstrapFrom.backupContentType": func() map[string]any {
		props := enumBase("mariadb")
		props["bootstrapFrom"] = map[string]any{"pointInTimeRecoveryRef": map[string]any{"name": "a"}}
		return props
	},
	// The operator skips its compression default for a backup of volume snapshots.
	"mariadb-physicalbackup.compression": func() map[string]any {
		return map[string]any{
			"mariaDbRef": enumMariadbRef(),
			"storage":    map[string]any{"volumeSnapshot": map[string]any{"volumeSnapshotClassName": "csi"}},
		}
	},
}

func enumMariadbRef() map[string]any {
	return map[string]any{"name": "db"}
}

func enumMariadbBackup() map[string]any {
	return map[string]any{
		"mariaDbRef": enumMariadbRef(),
		"storage":    map[string]any{"volume": map[string]any{"emptyDir": map[string]any{}}},
	}
}

func enumMariadbRestore() map[string]any {
	return map[string]any{"mariaDbRef": enumMariadbRef(), "backupRef": map[string]any{"name": "backup"}}
}

func enumMariadbSQLJob() map[string]any {
	return map[string]any{
		"mariaDbRef": enumMariadbRef(), "username": "app", "sql": "SELECT 1",
		"passwordSecretKeyRef": map[string]any{"name": "sql-credentials", "key": "password"},
	}
}

// enumPooler is a pooler with a named container of each list in its template,
// each with a restart rule: the Pooler asks for the name, and of a rule for its
// action, before it reads anything else of an entry.
func enumPooler() map[string]any {
	props := minimalPooler()
	rules := func() []any { return []any{map[string]any{"action": "Restart"}} }
	init := enumInitContainer()
	init["restartPolicyRules"] = rules()
	props["template"] = map[string]any{"spec": map[string]any{
		"containers":     []any{map[string]any{"name": "pgbouncer", "restartPolicyRules": rules()}},
		"initContainers": []any{init},
	}}
	return props
}

// enumImageCatalog holds images the registry rules take: each names a tag.
func enumImageCatalog() map[string]any {
	return map[string]any{
		"images":          []any{map[string]any{"major": 17, "image": "example.com/postgresql:17.2"}},
		"componentImages": []any{map[string]any{"key": "pgbouncer", "image": "example.com/pgbouncer:1.24.0"}},
	}
}

func enumContainer() map[string]any {
	return map[string]any{"name": "app", "image": "example.com/app:1.0.0"}
}

// enumInitContainer is the init container the enum tests set fields on. It is
// restartable, so that it may hold probes and a lifecycle.
func enumInitContainer() map[string]any {
	return map[string]any{"name": "init", "image": "example.com/init:1.0.0", "restartPolicy": "Always"}
}

func enumTemplate(restartPolicy string) map[string]any {
	spec := map[string]any{"containers": []any{enumContainer()}, "initContainers": []any{enumInitContainer()}}
	if restartPolicy != "" {
		spec["restartPolicy"] = restartPolicy
	}
	return map[string]any{"spec": spec}
}

func enumWorkload() map[string]any {
	return map[string]any{
		"selector": map[string]any{"matchLabels": map[string]any{"app": "x"}},
		"template": enumTemplate(""),
	}
}

func enumTemplateOnly() map[string]any {
	return map[string]any{"template": enumTemplate("")}
}

func enumJob() map[string]any {
	return map[string]any{"template": enumTemplate("Never")}
}

func enumSourceURL(url string) func() map[string]any {
	return func() map[string]any { return map[string]any{"url": url} }
}

func enumBinding() map[string]any {
	return map[string]any{"policyName": "p", "validationActions": []any{"Deny"}, "paramRef": enumParamRef()}
}

func enumRemoteWrite() map[string]any {
	return map[string]any{"remoteWrite": []any{map[string]any{"url": "http://example.com/write"}}}
}

func enumParamRef() map[string]any {
	return map[string]any{"name": "p", "parameterNotFoundAction": "Allow"}
}

func enumSpread() []any {
	return []any{map[string]any{"maxSkew": 1, "topologyKey": "kubernetes.io/hostname", "whenUnsatisfiable": "DoNotSchedule"}}
}

func enumExcluded() []any {
	return []any{map[string]any{"namespace": "x", "resource": "prometheusrules"}}
}

func enumWebhooks() map[string]any {
	return map[string]any{"webhooks": []any{map[string]any{
		"name":                    "w.example.com",
		"clientConfig":            map[string]any{"url": "https://example.com/hook"},
		"sideEffects":             "None",
		"admissionReviewVersions": []any{"v1"},
	}}}
}

func enumZones() map[string]any {
	return map[string]any{"zones": []any{map[string]any{"name": "a"}}}
}

func enumSecretStore() map[string]any {
	return map[string]any{"provider": map[string]any{"fake": map[string]any{"data": []any{map[string]any{"key": "k", "value": "v"}}}}}
}

// ciliumPolicyMinimal holds a rule under both of a network policy's properties,
// each call with its own maps: a path is written into one of them.
func ciliumPolicyMinimal() map[string]any {
	rule := func() map[string]any {
		return map[string]any{"endpointSelector": map[string]any{}, "ingress": []any{map[string]any{}}}
	}
	return map[string]any{"spec": rule(), "specs": []any{rule()}}
}

// enumBase is the fixture of a component type, or no properties.
func enumBase(kind string) map[string]any {
	if f, ok := enumFixtures[kind]; ok {
		return maps.Clone(f())
	}
	return map[string]any{}
}
