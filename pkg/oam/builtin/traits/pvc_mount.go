package traits

import (
	"strings"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// checkMountableClaim refuses a claim mountPath cannot mount: the volume takes
// the trait's `name`, so it has to be a DNS-1123 label, and a Block claim has no
// filesystem.
func checkMountableClaim(name string, claim components.PVCConfig) error {
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return errors.Errorf("name %q cannot name the volume mountPath adds: not a DNS-1123 label: %s", name, strings.Join(errs, "; "))
	}
	if claim.VolumeMode == corev1.PersistentVolumeBlock {
		return errors.Errorf("volumeMode %s: mountPath mounts a filesystem, and a %s claim has none; leave mountPath out (with any workload and container)", claim.VolumeMode, claim.VolumeMode)
	}
	return nil
}

// pvcMountDecorator wraps a component's config to mount the pvc trait's claim
// into the workloads and containers its target names. A non-RWX claim
// (components.NonRWXClaim) holds every Deployment it is mounted into to one pod,
// as a component volume does.
type pvcMountDecorator struct {
	decoratorBase
	// app is the component's application: NonRWXClaim and BuiltinDefaults
	// generate the inner objects with it.
	app *stack.Application
	// claimApp is the trait's sub-application, whose namespace the claim is
	// built in.
	claimApp   *stack.Application
	claimName  string
	volumeName string
	mountPath  string
	// singlePodClaim is the claim when only one pod can hold it, else nil.
	singlePodClaim *components.PVCConfig
	spec           targetSpec
	componentType  string
}

func newPVCMountDecorator(app, claimApp *stack.Application, config *PVCTraitConfig, volumeName, mountPath string, spec targetSpec, componentType string) stack.ApplicationConfig {
	dec := &pvcMountDecorator{
		decoratorBase: decoratorBase{Inner: app.Config},
		app:           app,
		claimApp:      claimApp,
		claimName:     config.Name,
		volumeName:    volumeName,
		mountPath:     mountPath,
		spec:          spec,
		componentType: componentType,
	}
	// The kind's claim carries no name of its own (GenerateClaim takes it), and
	// the rule reads and names the claim by it.
	claim := config.Claim
	claim.Name = config.Name
	if components.NonRWXClaim(claim) {
		dec.singlePodClaim = &claim
	}
	return wrapIfAugmenter(dec, app.Config)
}

func (d *pvcMountDecorator) targets(app *stack.Application, objects []*client.Object) ([]resolvedTarget, error) {
	return d.spec.resolve(targetContext{
		trait: "pvc", component: decoratedComponent(d.decoratorBase, app), componentType: d.componentType,
		mainContainer: app.Name, what: []string{"mountPath"},
	}, objects)
}

// Generate calls the inner config's Generate, resolves the workloads and
// containers the target names among its objects, checks every one of them, and
// only then writes the volume and its mounts.
func (d *pvcMountDecorator) Generate(app *stack.Application) ([]*client.Object, error) {
	objects, err := d.Inner.Generate(app)
	if err != nil {
		return nil, err
	}
	targets, err := d.targets(app, objects)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if err := d.check(t); err != nil {
			return nil, err
		}
	}
	for _, t := range targets {
		if dep, ok := t.workload.object.(*appsv1.Deployment); ok && d.singlePodClaim != nil {
			if _, err := components.ApplyNonRWXConstraint(dep, *d.singlePodClaim); err != nil {
				return nil, errors.Wrapf(err, "pvc mountPath: claim %q", d.claimName)
			}
		}
		t.workload.podSpec.Volumes = append(t.workload.podSpec.Volumes, corev1.Volume{
			Name: d.volumeName,
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: d.claimName},
			},
		})
		for _, container := range t.containers {
			container.VolumeMounts = append(container.VolumeMounts,
				corev1.VolumeMount{Name: d.volumeName, MountPath: d.mountPath})
		}
	}
	return objects, nil
}

func (d *pvcMountDecorator) check(t resolvedTarget) error {
	if err := checkPodNamespace(t, d.app.Namespace, d.claimApp.Namespace, "pvc mountPath", "mounts", "claim", d.claimName,
		"leave mountPath out (with any workload and container), or write the claim in the workload's own manifests"); err != nil {
		return err
	}
	hint := "rename the claim via the 'name' property"
	if err := checkStatefulSetClaimTemplate(t.workload.object, d.volumeName, "pvc mountPath", hint); err != nil {
		return err
	}
	if err := checkVolumeCollision(t.workload.podSpec, d.volumeName, "pvc mountPath", hint); err != nil {
		return err
	}
	for _, container := range t.containers {
		if err := checkContainerMountPath(container, d.mountPath,
			"pvc mountPath", "change the mountPath or the colliding volume's mount"); err != nil {
			return errors.Errorf("%w (container %q of %s/%s)", err, container.Name, t.workload.kind, t.workload.name)
		}
	}
	return nil
}

// deployments returns the Deployments of the inner config's objects that the
// claim is mounted into, and none when they cannot be told: Generate raises
// that error itself.
func (d *pvcMountDecorator) deployments() []*appsv1.Deployment {
	return targetedDeployments(d.Inner, d.app, d.targets)
}

// targetedDeployments is pvcMountDecorator.deployments for any trait that mounts a claim:
// the Deployments of inner's objects that targets resolves.
func targetedDeployments(inner stack.ApplicationConfig, app *stack.Application,
	targets func(*stack.Application, []*client.Object) ([]resolvedTarget, error),
) []*appsv1.Deployment {
	objects, err := inner.Generate(app)
	if err != nil {
		return nil
	}
	resolved, err := targets(app, objects)
	if err != nil {
		return nil
	}
	var deps []*appsv1.Deployment
	for _, t := range resolved {
		if dep, ok := t.workload.object.(*appsv1.Deployment); ok {
			deps = append(deps, dep)
		}
	}
	return deps
}

func setsRecreate(deps []*appsv1.Deployment, claim components.PVCConfig) bool {
	for _, dep := range deps {
		if filled, err := components.ApplyNonRWXConstraint(dep, claim); err == nil && filled {
			return true
		}
	}
	return false
}

// NonRWXClaim names the single-pod claim of the Deployment: the inner config's,
// else this trait's when it mounts one into a Deployment. The scaler reads it.
func (d *pvcMountDecorator) NonRWXClaim() string {
	if claim := d.decoratorBase.NonRWXClaim(); claim != "" {
		return claim
	}
	if d.singlePodClaim == nil || len(d.deployments()) == 0 {
		return ""
	}
	return d.claimName
}

// BuiltinDefaults implements oam.BuiltinDefaultReporter: strategy.type, when the
// trait is what sets a Deployment to Recreate.
func (d *pvcMountDecorator) BuiltinDefaults() []oam.BuiltinDefault {
	if d.singlePodClaim == nil || !setsRecreate(d.deployments(), *d.singlePodClaim) {
		return nil
	}
	return []oam.BuiltinDefault{{Path: "strategy.type", Ref: "pvc.strategy.type"}}
}
