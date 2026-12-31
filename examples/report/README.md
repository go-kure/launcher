# report

A report that runs on a schedule. It teaches a `CronJob`: what happens when a run is still busy as the
next one comes due, or fails, and which finished runs stay. The image `ghcr.io/example/report` stands
for your own. [All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/report --profile examples/cluster-profiles/minimal.yaml -n report
```

## What comes out

It writes: `CronJob`.

```yaml {shows="stdout"}
apiVersion: batch/v1
kind: CronJob
metadata:
  labels:
    app.kubernetes.io/component: daily
    app.kubernetes.io/instance: report
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: report.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: report
    launcher.gokure.dev/component: report-daily
    launcher.gokure.dev/part: report-daily
  name: report-daily
  namespace: report
spec:
  concurrencyPolicy: Forbid
  failedJobsHistoryLimit: 3
  jobTemplate:
    metadata:
      labels:
        app.kubernetes.io/component: daily
        app.kubernetes.io/instance: report
        app.kubernetes.io/name: report.example.org
        launcher.gokure.dev/application: report
        launcher.gokure.dev/component: report-daily
        launcher.gokure.dev/part: report-daily
    spec:
      activeDeadlineSeconds: 1800
      backoffLimit: 2
      template:
        metadata:
          labels:
            app.kubernetes.io/component: daily
            app.kubernetes.io/instance: report
            app.kubernetes.io/name: report.example.org
            launcher.gokure.dev/application: report
            launcher.gokure.dev/component: report-daily
            launcher.gokure.dev/part: report-daily
        spec:
          automountServiceAccountToken: false
          containers:
          - image: ghcr.io/example/report:1.0.0
            name: report
            resources:
              limits:
                memory: 128Mi
              requests:
                cpu: 100m
                memory: 128Mi
          restartPolicy: Never
  schedule: 0 6 * * *
  startingDeadlineSeconds: 3600
  successfulJobsHistoryLimit: 3
  timeZone: Etc/UTC
```

## When a run is late, long or failed

While a run is busy, no new one is started (`concurrencyPolicy: Forbid`). A run that comes due then
starts later or is skipped, and none starts more than an hour late (`startingDeadlineSeconds`).
Kubernetes does not promise exactly one run for each time on the schedule, so write a report that can
be run twice, or not at all, without harm.

A run that fails is tried up to twice more (`backoffLimit`). The whole run, retries included, is stopped
after 30 minutes (`activeDeadlineSeconds`), even with a retry left. The last three runs that succeeded
and the last three that failed are kept (the two history limits).

## The package

`cronjob` is the Kubernetes `CronJob` as it stands, so you write here what `webservice` and `worker` do
for you:

- the memory and CPU the container asks for and may use;
- no token of a service account in the Pod (`automountServiceAccountToken: false`);
- the restart policy, which Kubernetes asks of every job.

<details><summary>package.yaml</summary>

```yaml {file="examples/report/package.yaml"}
# A report that runs on a schedule.
# Builds on every profile in examples/cluster-profiles/.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: report.example.org
  version: v1.0.0
  description: A report that runs on a schedule.
spec:
  inputs:
    image:
      type: image
      default:
        registry: ghcr.io
        repository: example/report
        tag: 1.0.0
    schedule:
      type: string
      default: "0 6 * * *"
      description: When a run starts, as a cron line
    timeZone:
      type: string
      default: Etc/UTC
      description: The time zone of the schedule

  components:
    - id: daily
      type: cronjob@v1
      properties:
        schedule: "${ inputs.schedule }"
        timeZone: "${ inputs.timeZone }"
        # Start no run while one is busy, and none more than startingDeadlineSeconds late.
        # Kubernetes does not promise exactly one run for each time on the schedule.
        concurrencyPolicy: Forbid
        startingDeadlineSeconds: 3600
        successfulJobsHistoryLimit: 3 # runs that are kept after they end
        failedJobsHistoryLimit: 3
        jobTemplate:
          spec:
            backoffLimit: 2           # a failed run is tried up to twice more
            activeDeadlineSeconds: 1800 # for the whole run, retries included
            template:
              spec:
                restartPolicy: Never
                automountServiceAccountToken: false
                containers:
                  - name: report
                    image: "${ inputs.image.ref }"
                    resources:
                      requests:
                        cpu: 100m
                        memory: 128Mi
                      limits:
                        memory: 128Mi

  examples:
    daily:
      profile: examples/cluster-profile.yaml
```

</details>

## Cluster profiles

It builds on every shared profile: a `CronJob` needs nothing special from the cluster. For your own cluster,
[write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**Another schedule.** Quote a cron line with spaces for your shell, as in `'schedule=30 2 * * 1'`.

```bash
kurel build examples/report --profile examples/cluster-profiles/minimal.yaml -n report --set schedule=@weekly
```

```yaml {shows="part"}
  schedule: '@weekly'
```

**Your own time zone.**

```bash
kurel build examples/report --profile examples/cluster-profiles/minimal.yaml -n report \
  --set timeZone=Europe/Brussels
```

```yaml {shows="part"}
  timeZone: Europe/Brussels
```
