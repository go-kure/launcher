package components_test

import "maps"

// enumFixtures holds, per component type, properties its handler builds from, for
// the types that build from none or from less than the fields the enum tests set.
// TestKindEnums_EmptyStringMatchesTheHandler fails on a row that does not build.
var enumFixtures = map[string]func() map[string]any{
	"artifactgenerator": artifactGeneratorMinimal,
	"bucket": func() map[string]any {
		return map[string]any{"bucketName": "b", "endpoint": "s3.example.com"}
	},
	"certificate": certificateMinimal,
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
	"cnpg-backup":          cnpgBackupFull,
	"cnpg-database":        minimalDatabase,
	"cnpg-databaserole":    cnpgDatabaseRoleMinimal,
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
	"gitrepository":   enumSourceURL("https://example.com/repo.git"),
	"grpcroute":       gatewayRouteMinimal,
	"helmchart": func() map[string]any {
		return map[string]any{"chart": "podinfo", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "repo"}}
	},
	"helmrelease": func() map[string]any {
		return map[string]any{"chartRef": map[string]any{"kind": "OCIRepository", "name": "repo"}}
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

// enumBranches holds, per "<component>.<path>", a second set of properties for
// a field whose handler accepts "" only beside some other property.
var enumBranches = map[string]func() map[string]any{
	// A resource that names its apiVersion needs no default version for its kind.
	"fluxcd-receiver.resources[].kind": func() map[string]any {
		props := fluxReceiverMinimal()
		props["resources"] = []any{map[string]any{"apiVersion": "v1", "kind": "GitRepository", "name": "x"}}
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
	return map[string]any{"policyName": "p", "validationActions": []any{"Deny"}}
}

func enumRemoteWrite() map[string]any {
	return map[string]any{"remoteWrite": []any{map[string]any{"url": "http://example.com/write"}}}
}

// enumBase is the fixture of a component type, or no properties.
func enumBase(kind string) map[string]any {
	if f, ok := enumFixtures[kind]; ok {
		return maps.Clone(f())
	}
	return map[string]any{}
}
