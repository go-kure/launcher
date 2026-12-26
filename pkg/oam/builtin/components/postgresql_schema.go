package components

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// The blocks of postgresql that are declared here are closed: each publishes
// the keys the parser reads (postgresql.go's key lists) and no other, so a key
// outside them is refused by the document check as it is by the parser. Where a
// key means what a field of a CloudNativePG kind means, its type and text are
// that field's (cnpgField); the rest is in launcher's words. A fixed set is the
// parser's.

// cnpgField is the field at path of schema, a CloudNativePG kind's, as
// postgresql declares it: the type and the text, with no mark, gate or decode
// flag of the kind's. A step of path below a list is a field of its entries.
func cnpgField(schema map[string]oam.PropertySchema, path ...string) oam.PropertySchema {
	node := schema[path[0]]
	for _, name := range path[1:] {
		if node.Items != nil {
			node = *node.Items
		}
		node = node.Properties[name]
	}
	field := oam.PropertySchema{Type: node.Type, Description: node.Description}
	if node.AdditionalPropertiesSchema != nil {
		field.AdditionalProperties = true
		field.AdditionalPropertiesSchema = &oam.PropertySchema{Type: node.AdditionalPropertiesSchema.Type, Description: node.AdditionalPropertiesSchema.Description}
	}
	if node.Items != nil {
		field.Items = &oam.PropertySchema{Type: node.Items.Type, Description: node.Items.Description}
	}
	return field
}

// schemaPostgresqlBlocks declares the blocks of postgresql that the parser
// reads key by key, and takes the CA and credential references of both object
// stores from cnpg-objectstore.
func schemaPostgresqlBlocks(schema map[string]oam.PropertySchema) {
	cluster := (&CnpgClusterHandler{}).PropertySchema()
	database := (&CnpgDatabaseHandler{}).PropertySchema()
	pooler := (&CnpgPoolerHandler{}).PropertySchema()
	store := (&CnpgObjectStoreHandler{}).PropertySchema()

	object := func(desc string, fields map[string]oam.PropertySchema) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeObject, Description: desc, Properties: fields}
	}
	list := func(desc, itemDesc string, fields map[string]oam.PropertySchema) oam.PropertySchema {
		item := object(itemDesc, fields)
		return oam.PropertySchema{Type: oam.PropertyTypeArray, Description: desc, Items: &item}
	}
	str := func(desc string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeString, Description: desc}
	}
	boolean := func(desc string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeBoolean, Description: desc}
	}
	integer := func(desc string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeInteger, Description: desc}
	}
	required := func(s oam.PropertySchema) oam.PropertySchema {
		s.Required = true
		return s
	}

	schema["monitoring"] = object("Monitoring settings, including the PodMonitor toggle and custom queries.", map[string]oam.PropertySchema{
		"enabled": boolean("true, the Cluster's monitoring is built, with a PodMonitor. Required where customQueries holds an entry."),
		"customQueries": list("Custom metric queries, each read from a key of a ConfigMap in the namespace.", "One set of queries.", map[string]oam.PropertySchema{
			"name": required(str("The name of the ConfigMap that holds the queries.")),
			"key":  required(str("The key of the ConfigMap that holds them.")),
		}),
	})

	poolMode := withEnum(cnpgField(pooler, "pgbouncer", "poolMode"), string(PoolModeSession), string(PoolModeTransaction), string(PoolModeStatement))
	schema["pooler"] = object("PgBouncer connection pooler settings. Where instances, type, poolMode or image is written, or parameters holds a value, enabled must be written.", map[string]oam.PropertySchema{
		"enabled":    boolean("true, a Pooler is emitted in front of the Cluster."),
		"instances":  integer("Number of PgBouncer pods. Default 3."),
		"type":       withEnum(str("Service the pooler forwards to. Default rw."), "rw", "ro"),
		"poolMode":   poolMode,
		"parameters": cnpgField(pooler, "pgbouncer", "parameters"),
		"image":      str("The PgBouncer image, by tag or digest. When omitted the operator chooses it, which a policy registry allowlist refuses."),
	})

	// CloudNativePG's text speaks of listed standbys, which postgresql does not read.
	method := required(withEnum(str("How the synchronous standbys are chosen: any (quorum-based) or first (priority-based)."), "any", "first"))
	schema["replication"] = object("Replication settings.", map[string]oam.PropertySchema{
		"synchronous": object("Synchronous replication.", map[string]oam.PropertySchema{
			"method":         method,
			"number":         integer("Number of synchronous standbys, 0 or more. Default 1."),
			"dataDurability": withEnum(cnpgField(cluster, "postgresql", "synchronous", "dataDurability"), "required", "preferred"),
		}),
	})

	schema["postgresql"] = object("PostgreSQL server settings.", map[string]oam.PropertySchema{
		"parameters": cnpgField(cluster, "postgresql", "parameters"),
	})

	schema["inheritedMetadata"] = object("Labels and annotations propagated to the generated resources.", map[string]oam.PropertySchema{
		"labels":      cnpgField(cluster, "inheritedMetadata", "labels"),
		"annotations": cnpgField(cluster, "inheritedMetadata", "annotations"),
	})

	schema["affinity"] = object("Pod scheduling. Writing the block, empty included, switches pod anti-affinity on, unless enablePodAntiAffinity is false.", map[string]oam.PropertySchema{
		"enablePodAntiAffinity": boolean("Whether the instances repel each other. Default true where affinity is written."),
		"topologyKey":           str("The node label the anti-affinity spreads the instances over. Default kubernetes.io/hostname."),
		"podAntiAffinityType":   withEnum(str("Whether the anti-affinity is a preference or a requirement. Default preferred."), "preferred", "required"),
		"nodeSelector":          cnpgField(cluster, "affinity", "nodeSelector"),
	})

	schema["externalClusters"] = list("External clusters a pg_basebackup bootstrap copies from. A recovery source is recovery.source.", "A single external cluster definition.", map[string]oam.PropertySchema{
		"name":                 required(cnpgField(cluster, "externalClusters", "name")),
		"connectionParameters": cnpgField(cluster, "externalClusters", "connectionParameters"),
	})

	role := func(name string) oam.PropertySchema { return cnpgField(cluster, "managed", "roles", name) }
	schema["managedRoles"] = list("Database roles created and reconciled by the operator.", "A single managed role definition.", map[string]oam.PropertySchema{
		"name":            required(role("name")),
		"ensure":          withEnum(role("ensure"), "present", "absent"),
		"login":           role("login"),
		"superuser":       role("superuser"),
		"createdb":        role("createdb"),
		"createrole":      role("createrole"),
		"replication":     role("replication"),
		"inherit":         boolean("Whether the role inherits the privileges of the roles it is a member of. The operator's default (true) applies when omitted."),
		"connectionLimit": integer("How many concurrent connections the role may make, -1 for no limit. 0 is refused: set login: false. The operator's default (-1) applies when omitted."),
		"passwordSecret":  str("The name of the Secret in the namespace that holds the role's password."),
		"comment":         role("comment"),
		"inRoles":         role("inRoles"),
	})

	schema["databases"] = list("Databases created and reconciled within the cluster.", "A single database definition.", map[string]oam.PropertySchema{
		"name":                  required(cnpgField(database, "name")),
		"owner":                 required(cnpgField(database, "owner")),
		"objectName":            str("Name of the generated Database object, used as written. Default <component>-<name>."),
		"ensure":                withEnum(cnpgField(database, "ensure"), "present", "absent"),
		"databaseReclaimPolicy": withEnum(cnpgField(database, "databaseReclaimPolicy"), "retain", "delete"),
		"extensions": list("Extensions of the database.", "One extension.", map[string]oam.PropertySchema{
			"name":   required(cnpgField(database, "extensions", "name")),
			"ensure": withEnum(cnpgField(database, "extensions", "ensure"), "present", "absent"),
		}),
	})

	// The two references inside an object store are CloudNativePG's own types,
	// which the parser decodes strictly: their nodes are cnpg-objectstore's, open
	// and read in any letter case. Their required marks are the CRD's, so the
	// document check refuses an SSE-C reference without its name or key, which
	// the parser would write empty.
	configuration := store["configuration"]
	for _, objectStore := range []oam.PropertySchema{
		schema["backup"].Properties["objectStore"],
		schema["recovery"].Properties["source"].Properties["objectStore"],
	} {
		for _, name := range []string{"endpointCA", "s3Credentials"} {
			ref := cloneSchema(configuration.Properties[name])
			ref.Description = objectStore.Properties[name].Description
			ref.Required = objectStore.Properties[name].Required
			objectStore.Properties[name] = ref
		}
	}
}
