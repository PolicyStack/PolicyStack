# Building clusters

You build, upgrade, scale and destroy OpenShift clusters by editing fleet files. Read [Cluster lifecycle](../concepts/lifecycle.md) first for the model and the engine choice. Every key and generated object: [Lifecycle keys](../reference/lifecycle.md).

!!! warning "Preview"
    No lifecycle engine or platform is stable yet; a framework minor may change their behaviour ([Maturity](../reference/compatibility.md#maturity)). Pin clusters the hub builds to tags.

## Prerequisites

On every hub that builds clusters:

- ACM 2.16 or later.
- The hub manages itself: `oc get managedcluster -l local-cluster=true` returns one cluster, as ACM does by default ([why](../concepts/lifecycle.md#how-a-policy-builds-a-cluster); Global Hub default mode: [Global Hub](global-hub.md#lifecycle)).
- The hub's own fleet file `fleet/hubs/<hubName>.yaml` exists ([Add the hub's fleet file](../start/install.md#add-the-hubs-fleet-file)). CI fails a cluster whose `hub` has no hub file (POLICY050), which catches typos. Hub-side settings, such as `stack.cim` for bare metal, go in the layers that file reads.
- For `hypershift`: `oc get managedclusteraddon hypershift-addon -n local-cluster` shows `AVAILABLE True` (on by default).

## Build a cluster

1. Create the credential Secret on the hub with `oc`, in any namespace, and never commit it. Each [example](#examples) shows its keys and command. The hub copies it into per-cluster Secrets on every evaluation, so a rotated key reaches existing clusters without a merge. Keep it for the cluster's life: destroy never deletes it, and without it every later step stops.
2. Add `fleet/<cluster>.yaml` with `hub`, `version` and `install`. The file name is the cluster name, a DNS label of at most 30 characters ([Naming limits](../concepts/policies.md#naming-limits)). Shared `install` settings come from a [values layer](#values).
3. Merge to the default branch. Within about 6 minutes `oc get applications.argoproj.io -n openshift-gitops lifecycle-<cluster>` shows the Application, rendering `lifecycle/` at the fleet file's [`revision`](../reference/fleet.md#revision).
4. [Watch the build](#watching-a-build). Policy `present-lifecycle-<cluster>` runs its [steps](../concepts/lifecycle.md#the-step-chain) in order and is Compliant when the cluster is built.

!!! warning "Check before merging"
    - Most `install` keys are [fixed at create](../concepts/lifecycle.md#immutable-fields): a later change is refused, not rebuilt. A change to `install.hive.installConfig` raises no error and never reaches the running cluster.
    - An imported, hand-built or console-built cluster is never adopted: `guard` refuses it with `... not built by lifecycle` ([Ownership](../concepts/lifecycle.md#ownership)). Remove `hub`, `state` and `install` again; the cluster keeps its Day-2 config.

## Values

Lifecycle reads the same [values cascade](../concepts/values.md#order) as Day-2, starting from [`lifecycle/values.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/lifecycle/values.yaml), with the fleet file's `install` above every layer. The examples below list upstream's platform layers in `valueFiles`. If you did not pick them at [install](../concepts/values.md#example-files), copy the one you need from [`values/platforms/`](https://github.com/PolicyStack/PolicyStack/tree/main/values/platforms) and read it first.

| Layer | Sets |
|---|---|
| `platforms/aws.yaml` | `engine: hive`, credential `hive-credentials/aws`, 3 control-plane + 3 worker amd64 `m6i.xlarge`, `OVNKubernetes` with machine network `10.0.0.0/16` |
| `platforms/vmware.yaml` | `engine: hive`, credential `hive-credentials/vsphere`, 3 control-plane + 3 worker amd64 at installer default size |
| `platforms/baremetal.yaml` | `engine: siteconfig`, credentials `bm-credentials/hostinventory` and `bm-credentials/bmc` |
| `platforms/kubevirt.yaml` | `platform: KubeVirt`, credential `open-cluster-management/kubevirt-secret`, NodePool `workers` with 2 replicas |
| `platforms/agent.yaml` | `platform: Agent`, credential `hcp-credentials/hostinventory`, `agentNamespace: hardware-inventory` |

`aws`, `vmware` and `baremetal` also select the matching `infraNodes` and `storageNodes` Day-2 policies, so imported clusters on those platforms list the same layer. Per-cluster `install` settings you'd rather keep out of the fleet file go in `values/clusters/<cluster>.yaml`, read after every listed layer. `version` and `channel` stay in the fleet file ([why](upgrades.md#how-it-works)).

!!! warning "Shared layers reach the build too"
    - Maps merge, lists replace ([Merge rules](../concepts/values.md#merge-rules)): `installConfig.compute` in the fleet file replaces the layer's whole list.
    - Changing a fixed-at-create key like `baseDomain` in a layer turns every existing cluster reading it NonCompliant.
    - The lifecycle chart schema-checks every `stack.*` key in its layers, so an element typo in a shared layer (`certManager: Additional property enabeld is not allowed`) also fails every `lifecycle-<cluster>` render that reads it.
    - `global.remediationAction: inform` ([Dry run](rollout.md#dry-run)) sets the lifecycle Policy to inform too: nothing is built, and `state: absent` destroys nothing.

## Examples

Copy one, change names and addresses, merge.

=== "AWS"

    Needs a public Route 53 zone for `baseDomain` and EC2 quota.

    ```sh
    oc create namespace hive-credentials
    oc create secret generic aws -n hive-credentials \
      --from-literal=aws_access_key_id=<key> --from-literal=aws_secret_access_key=<secret> \
      --from-file=pullSecret=pull-secret.json --from-file=ssh-publickey=id_ed25519.pub # (1)!
    ```

    1.  Optional: the labels `cluster.open-cluster-management.io/credentials=` and `cluster.open-cluster-management.io/type=<type>` list the Secret under Credentials in the console. Nothing else reads them.

    The fleet file is the one in the [worked example](../concepts/lifecycle.md#worked-example): `platforms/aws.yaml` plus `baseDomain` and `hive.platform.aws.region`. `hive.platform` takes exactly one of `aws`, `gcp`, `azure` or `vsphere`. `hive.installConfig` takes any [install-config](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/installing_on_aws/) content; the chart's `apiVersion`, `metadata.name`, `baseDomain` and `platform` win over it, Hive fills in `pullSecret`, and `sshKey` defaults to the credential's `ssh-publickey`. Keep `architecture: amd64` on each pool, or the install follows the hub node's architecture.

    ??? example "Single node"
        One node runs every workload, so raise its size. `compute` is a list and replaces the layer's whole list:

        ```yaml
        install:
          hive:
            installConfig:
              controlPlane:
                replicas: 1
                platform:
                  aws:
                    type: m6i.2xlarge
              compute:
                - name: worker
                  architecture: amd64
                  replicas: 0
        ```

=== "GCP"

    Needs a public Cloud DNS zone for `baseDomain`, a service account with the [installer's roles](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/installing_on_gcp/) or Owner, and the compute, dns, iam, cloudresourcemanager and serviceusage APIs.

    ```sh
    oc create namespace hive-credentials   # once per hub
    oc create secret generic gcp -n hive-credentials \
      --from-file=osServiceAccount.json=sa-key.json \
      --from-file=pullSecret=pull-secret.json --from-file=ssh-publickey=id_ed25519.pub
    ```

    ```yaml
    # fleet/ocp-gcp.yaml
    revision: main
    hub: acm-dc1
    version: 4.20.8
    channel: stable-4.20
    install:
      engine: hive
      credential:
        namespace: hive-credentials
        name: gcp
      baseDomain: gcp.example.com
      hive:
        platform:
          gcp:
            projectID: my-project
            region: us-central1
        installConfig:
          controlPlane:
            name: master
            architecture: amd64
            replicas: 3
            platform:
              gcp:
                type: n2-standard-4
          compute:
            - name: worker
              architecture: amd64
              replicas: 3
              platform:
                gcp:
                  type: n2-standard-4
    ```

=== "Azure"

    Needs an Azure DNS zone for `baseDomain` in `baseDomainResourceGroupName`, and a service principal with Contributor and User Access Administrator on the subscription.

    ```sh
    cat > sp.json <<EOF
    {"subscriptionId":"<sub>","clientId":"<appId>","clientSecret":"<password>","tenantId":"<tenant>"}
    EOF
    oc create namespace hive-credentials   # once per hub
    oc create secret generic azure -n hive-credentials \
      --from-file=osServicePrincipal.json=sp.json \
      --from-file=pullSecret=pull-secret.json --from-file=ssh-publickey=id_ed25519.pub
    ```

    ```yaml
    # fleet/ocp-azure.yaml
    revision: main
    hub: acm-dc1
    version: 4.20.8
    channel: stable-4.20
    install:
      engine: hive
      credential:
        namespace: hive-credentials
        name: azure
      baseDomain: azure.example.com
      hive:
        platform:
          azure:
            region: eastus
            baseDomainResourceGroupName: dns-rg
        installConfig:
          controlPlane:
            name: master
            architecture: amd64
            replicas: 3
            platform:
              azure:
                type: Standard_D8s_v5
          compute:
            - name: worker
              architecture: amd64
              replicas: 3
              platform:
                azure:
                  type: Standard_D4s_v5
    ```

=== "vSphere"

    Needs vCenter and ESXi 7.0.2+, vCenter on port 443, DNS for `api.<cluster>.<baseDomain>` and `*.apps.<cluster>.<baseDomain>` pointing at the VIPs, and DHCP unless `hive.platform.vsphere.hosts` sets static IPs. Inventory paths are absolute. More than one failure domain needs the `openshift-region` and `openshift-zone` tag categories attached to the datacenters and clusters. The hub downloads the RHCOS OVA unless `topology.template` names one.

    `cacertificate` is the vCenter CA in PEM, from `https://<vcenter>/certs/download.zip` (`certs/lin/*.0`), required even for a publicly trusted vCenter. Use `--from-literal` for the login: a trailing newline fails the install.

    ```sh
    oc create namespace hive-credentials   # once per hub
    oc create secret generic vsphere -n hive-credentials \
      --from-literal=username=<user> --from-literal=password=<password> \
      --from-file=cacertificate=vcenter-ca.pem \
      --from-file=pullSecret=pull-secret.json --from-file=ssh-publickey=id_ed25519.pub
    ```

    ```yaml
    # fleet/ocp-vsphere.yaml
    revision: main
    hub: acm-dc1
    version: 4.20.8
    channel: stable-4.20
    valueFiles:
      - platforms/vmware.yaml
    install:
      baseDomain: vsphere.example.com
      hive:
        platform:
          vsphere: # (1)!
            apiVIPs: [10.0.10.5]
            ingressVIPs: [10.0.10.6]
            vcenters:
              - server: vcenter.example.com # (2)!
                datacenters: [dc1]
            failureDomains:
              - name: dc1-cl1
                region: dc1
                zone: cl1
                server: vcenter.example.com
                topology:
                  datacenter: dc1
                  computeCluster: /dc1/host/cl1
                  datastore: /dc1/datastore/ds1
                  networks: [ocp-vlan10]
        installConfig:
          networking:
            machineNetwork:
              - cidr: 10.0.10.0/24 # (3)!
    ```

    1. The installer's `platform.vsphere`, also the ClusterDeployment's `infrastructure`. Fixed at create.
    2. Every vCenter logs in with the credential. `user` and `password` here are refused.
    3. Holds the node IPs and both VIPs.

    ??? example "Static IPs, two failure domains"
        `hosts` lists exactly one `bootstrap`, then one entry per control-plane and compute replica.

        ```yaml
        vsphere:
          apiVIPs: [10.0.10.5]
          ingressVIPs: [10.0.10.6]
          vcenters:
            - {server: vcenter.example.com, datacenters: [dc1]}
          failureDomains:
            - {name: dc1-cl1, region: dc1, zone: cl1, server: vcenter.example.com,
               topology: {datacenter: dc1, computeCluster: /dc1/host/cl1, datastore: /dc1/datastore/ds1, networks: [ocp-vlan10]}}
            - {name: dc1-cl2, region: dc1, zone: cl2, server: vcenter.example.com,
               topology: {datacenter: dc1, computeCluster: /dc1/host/cl2, datastore: /dc1/datastore/ds2, networks: [ocp-vlan10]}}
          hosts:
            - {role: bootstrap, networkDevice: {ipAddrs: [10.0.10.10/24], gateway: 10.0.10.1, nameservers: [10.0.0.53]}}
            - {role: control-plane, failureDomain: dc1-cl1, networkDevice: {ipAddrs: [10.0.10.11/24], gateway: 10.0.10.1, nameservers: [10.0.0.53]}}
            # two more control-plane entries (.12 in dc1-cl2, .13 in dc1-cl1)
            - {role: compute, failureDomain: dc1-cl1, networkDevice: {ipAddrs: [10.0.10.21/24], gateway: 10.0.10.1, nameservers: [10.0.0.53]}}
            # two more compute entries (.22 in dc1-cl2, .23 in dc1-cl1)
        ```

    !!! warning "Static IPs and Day-2 nodes"
        With `hosts`, the installer creates the workers as standalone Machines and leaves the worker MachineSets at 0, drawing addresses from an IPPool that no IPAM controller serves. New Machines (`oc scale machineset`, or the `infraNodes` and `storageNodes` elements) never get an address. Use DHCP if you will add nodes after install, or install an IPAM controller on the cluster yourself.

    !!! note "Hibernation and password rotation"
        Hive cannot hibernate vSphere clusters: leave `install.hive.clusterDeployment.spec.powerState` unset. To rotate the vCenter password, update both the credential on the hub (copied to `<cluster>-creds`, which Hive uses to destroy the cluster) and `kube-system/vsphere-creds` on the cluster, which its storage and machine controllers use and nothing updates for you.

=== "Bare metal"

    Needs:

    - The [`cim`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/cim) element (central infrastructure management) on the hub: `stack.cim.enabled: true` in a layer the hub reads (`fleet/hubs/<hubName>.yaml` or `values/clusters/<hubName>.yaml`), not the new cluster's. It manages the Provisioning CR, AgentServiceConfig `agent` and the MultiClusterHub `siteconfig` component; Policy `ready-cim-<hubName>` in `pstack` is Compliant once they run.
    - On the hub, yourself: a default StorageClass (or `stack.cim.config.storage.storageClass`) and [the bare-metal ports](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/clusters/). An AWS hub also needs the Network Load Balancer ingress controller from Red Hat's procedure for enabling central infrastructure management on AWS, so hosts can reach the assisted service ([Clusters](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/clusters/)).
    - Hosts with a virtual-media BMC the hub reaches; hosts reach the hub's image service and API.
    - DNS for `api.<cluster>.<baseDomain>` from hosts and hub. Multi-node adds `api-int` and `*.apps`.
    - Disconnected: mirrors and RHCOS images on the hub ([Bare metal](disconnected.md#bare-metal)).

    ```sh
    oc create namespace bm-credentials
    oc create secret generic hostinventory -n bm-credentials \
      --from-file=pullSecret=pull-secret.json --from-file=ssh-publickey=id_ed25519.pub # (1)!
    oc create secret generic bmc -n bm-credentials --from-literal=username=<user> --from-literal=password=<password>
    ```

    1.  One key only: the stock templates fold a second into the first, so `present-cluster-<cluster>` fails with `install.credential ssh-publickey must hold one key`. With `siteconfig.fips` use RSA or ECDSA: FIPS mode disables ed25519.

    ```yaml
    # fleet/sno-edge.yaml
    revision: main
    hub: acm-dc1
    version: 4.20.8
    channel: stable-4.20
    valueFiles:
      - platforms/baremetal.yaml # (1)!
    install:
      baseDomain: edge.example.com
      siteconfig:
        machineNetwork: [10.20.30.0/24]
        nodes: # (2)!
          sno-edge.edge.example.com:
            bmcAddress: idrac-virtualmedia://10.20.0.11/redfish/v1/Systems/System.Embedded.1 # (3)!
            bootMACAddress: "00:11:22:33:44:55" # (4)!
            rootDeviceHints:
              deviceName: /dev/sda
    ```

    1.  `engine: siteconfig`, the credential and the BMC Secret, whose login is used for every node.
    2.  Keyed by host name. `role` defaults to `master`; set `role: worker` for workers.
    3.  `idrac-virtualmedia://` for Dell, `ilo5-` or `ilo4-virtualmedia://` for HPE, `redfish-virtualmedia://` otherwise ([all keys](../reference/lifecycle.md#install-keys)). Other schemes need a provisioning network, which the `cim` default doesn't have, so the schema refuses them.
    4.  Keep the quotes: an unquoted MAC is not read as a string by YAML.

    !!! warning "Check before merging"
        SiteConfig allows no spec change until the install completes, and after it only adding and removing workers. A failed install is not retried ([When a build fails](#when-a-build-fails)). The stock BareMetalHost template also hard-codes `disableCertificateVerification: true`: keep BMCs on a restricted network.

    ??? example "Three nodes"
        `HighlyAvailable` follows from the masters:

        ```yaml
        install:
          siteconfig:
            machineNetwork: [10.20.40.0/24]
            apiVIPs: [10.20.40.5]
            ingressVIPs: [10.20.40.6]
            nodes:
              m0.bm-ha.dc1.example.com:
                bmcAddress: redfish-virtualmedia://10.20.0.21/redfish/v1/Systems/1
                bootMACAddress: "00:11:22:33:44:01"
              m1.bm-ha.dc1.example.com: ...
              m2.bm-ha.dc1.example.com: ...
        ```

    Image-based install of a single node: `siteconfig.templates: ibi` ([requirements](../reference/lifecycle.md#install-keys)).

=== "KubeVirt"

    Needs OpenShift Virtualization and a LoadBalancer implementation such as MetalLB on the hub; the hosted API server is a `LoadBalancer` Service.

    ```sh
    oc create secret generic kubevirt-secret -n open-cluster-management \
      --from-file=pullSecret=pull-secret.json --from-file=ssh-publickey=id_ed25519.pub
    ```

    ```yaml
    # fleet/hcp-kubevirt.yaml
    revision: main
    hub: acm-dc1
    version: 4.20.8
    channel: stable-4.20
    valueFiles:
      - platforms/kubevirt.yaml # (1)!
    ```

    1.  `engine` defaults to `hypershift`; the layer sets `platform: KubeVirt` (no default: without it the render fails with `install.platform is required`), the credential and NodePool `hcp-kubevirt-workers` with 2 replicas. Without `baseDomain`, HyperShift uses the hub's ingress domain. The chart generates each pool's `clusterName`, platform, release image and `management.upgradeType` (`Replace` on KubeVirt) and merges `install.nodePools.<pool>` over them, except `release`, which is always set from `version`; a pool without `replicas` has 0 nodes.

=== "Agent"

    Needs:

    - An AgentServiceConfig (`stack.cim` on the hub, as for bare metal) and a hub LoadBalancer, as for KubeVirt.
    - An InfraEnv in `agentNamespace`, with hosts booted from its discovery ISO, approved, and labeled to match `agentLabelSelector`. PolicyStack creates none of this; follow [Host inventory](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/clusters/) (approve with `oc patch agent <id> -n hardware-inventory --type merge -p '{"spec":{"approved":true}}'`, then `oc label agent <id> -n hardware-inventory example.com/cluster=hcp-agent`).
    - DNS for `*.apps.<cluster>.<baseDomain>` at the guest ingress.

    ```sh
    oc create namespace hcp-credentials
    oc create secret generic hostinventory -n hcp-credentials \
      --from-file=pullSecret=pull-secret.json --from-file=ssh-publickey=id_ed25519.pub
    ```

    ```yaml
    # fleet/hcp-agent.yaml
    revision: main
    hub: acm-dc1
    version: 4.20.8
    channel: stable-4.20
    valueFiles:
      - platforms/agent.yaml
    install:
      baseDomain: dc1.example.com
      nodePools:
        workers:
          replicas: 2
          platform:
            agent:
              agentLabelSelector: # (1)!
                matchLabels:
                  example.com/cluster: hcp-agent
    ```

    1.  A pool without a selector claims any free Agent in `agentNamespace`.

    Upstream's [`values/clusters/hcp-agent.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/values/clusters/hcp-agent.yaml) shows a complete cluster: fixed hostnames for every `services` entry, a hub-side MetalLB pool for the hosted API in `install.manifests` (created before the HostedCluster), and the `metallb` element as Day-2 config giving the guest router a fixed address for the `*.apps` record.

=== "None"

    For VMs or hosts ACM cannot provision: no machines are created, and you boot each worker from the NodePool's Ignition. Needs a credential with `pullSecret` and `ssh-publickey` (as in the Agent tab), a hub LoadBalancer, and DNS for `*.apps.<cluster>.<baseDomain>` at the workers (router on host ports 80/443).

    ```yaml
    # fleet/hcp-none.yaml
    revision: main
    hub: acm-dc1
    version: 4.20.8
    channel: stable-4.20
    install:
      platform: None
      credential:
        namespace: hcp-credentials
        name: hostinventory
      baseDomain: dc1.example.com
      nodePools:
        workers: {}
    ```

    Add a worker once the HostedCluster is up. The control plane runs in namespace `<install.namespace>-<cluster>` (`clusters-hcp-none`); the admin kubeconfig Secret is in `install.namespace` (`clusters`).

    ```sh
    # Ignition pointer config with the ignition server URL, token and CA
    oc get secret -n clusters-hcp-none -o name | grep user-data-hcp-none-workers \
      | xargs oc get -n clusters-hcp-none -o jsonpath='{.data.value}' | base64 -d > worker.ign
    # Boot RHCOS with worker.ign as Ignition or cloud user data, then approve its CSRs twice,
    # a minute apart: client, then serving certificate
    oc extract secret/hcp-none-admin-kubeconfig -n clusters --to=- > hcp-none.kubeconfig
    oc --kubeconfig hcp-none.kubeconfig get csr -o name | xargs oc --kubeconfig hcp-none.kubeconfig adm certificate approve
    ```

    !!! warning "Workers on AWS"
        The default service network `172.31.0.0/16` is the AWS default VPC range: set `hostedCluster.spec.networking.serviceNetwork` to another range at create. A single worker also needs `hostedCluster.spec.infrastructureAvailabilityPolicy: SingleReplica`.

## Pre-install checks

`install.precheck` holds a cluster's first build until checks you already run pass, typically a Tekton pipeline or Ansible job that tests switches, DNS records, load balancers or firewall rules. Each entry is a hub object that starts one run, such as a `PipelineRun` or an `AnsibleJob`, plus the `status` it must reach. The `precheck` step creates the objects, and since only their controller writes `status`, it reports `Waiting for install.precheck to pass: …` until every run succeeds. Until then nothing is built: no cloud resources, no BMC powered on.

Once the engine's root object exists the step renders nothing, so upgrades, scaling and destroy never wait on the checks. `cleanup` deletes the objects still listed after a destroy, so a rebuild under the same name runs the checks again.

!!! warning "Use a kind with a status subresource"
    `PipelineRun`, `AnsibleJob` and `batch/v1` `Job` qualify. A custom resource whose CRD allows `status` without a status subresource stores your `status` as given, so the step passes at once and checks nothing. A kind with no `status` field, such as a ConfigMap, fails the create.

The runs execute on the hub (or on AAP's execution nodes), which need network access to whatever the checks test.

=== "Tekton"

    Needs OpenShift Pipelines on the hub: the [`pipelines`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/pipelines) element in a layer the hub reads. Tekton's git resolver fetches the Pipeline from your repository at run time.

    ```sh
    oc create namespace precheck
    oc create secret generic git-token -n precheck --from-literal=token=<token>                  # (1)!
    oc create secret generic infra-checks -n precheck --from-file=ssh-privatekey=id_ed25519     # (2)!
    ```

    1.  Only for a private repository; the git resolver reads key `token`.
    2.  Whatever your Pipeline's workspaces mount, such as device credentials.

    ```yaml
    # fleet/ocp-aws.yaml
    install:
      precheck:
        - apiVersion: tekton.dev/v1
          kind: PipelineRun
          metadata:
            name: infra-checks-ocp-aws-1 # (1)!
            namespace: precheck
          spec:
            pipelineRef:
              resolver: git
              params:
                - {name: url, value: https://git.example.com/netops/infra-checks.git}
                - {name: revision, value: v2.3.0} # (2)!
                - {name: pathInRepo, value: pipelines/infra-checks.yaml}
                - {name: gitToken, value: git-token}
            params: # (3)!
              - {name: cluster, value: ocp-aws}
              - {name: base-domain, value: aws.example.com}
            workspaces:
              - name: credentials
                secret:
                  secretName: infra-checks
          status:
            conditions: # (4)!
              - type: Succeeded
                status: "True"
    ```

    1.  Unique on the hub: include the cluster name. Bump the suffix to run the checks again ([below](#when-a-check-fails)).
    2.  A tag or SHA, so a change to the Pipeline does not alter checks already run.
    3.  `params` and `workspaces` are whatever your Pipeline declares.
    4.  Tekton sets `Succeeded` to `True` when every task passes, `False` when one fails. Only `type` and `status` are compared.

    Follow it with `tkn pipelinerun logs -n precheck infra-checks-ocp-aws-1`.

=== "AAP"

    Needs AAP on the hub from the [`aap`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/aap) element in a layer the hub reads. Its operator includes the Resource Operator, which turns an `AnsibleJob` into a launch of a job template, and watches only `ansible-automation-platform`, so the Secret and the AnsibleJob go there.

    In AAP, create a job template that runs your playbook with **Prompt on launch** on for **Variables** (or a survey); otherwise AAP refuses the launch. In the platform gateway (**Access Management > Users > _user_ > Tokens**), create a **Write** token for a user that can run it:

    ```sh
    oc create secret generic aap-token -n ansible-automation-platform \
      --from-literal=host=https://$(oc get route aap -n ansible-automation-platform -o jsonpath='{.spec.host}') \
      --from-literal=token=<token>
    ```

    ```yaml
    # fleet/ocp-aws.yaml
    install:
      precheck:
        - apiVersion: tower.ansible.com/v1alpha1
          kind: AnsibleJob
          metadata:
            name: infra-checks-ocp-aws-1 # (1)!
            namespace: ansible-automation-platform
          spec:
            connection_secret: aap-token
            job_template_name: Infra pre-install checks
            extra_vars: # (2)!
              cluster: ocp-aws
              base_domain: aws.example.com
          status:
            ansibleJobResult:
              status: successful # (3)!
    ```

    1.  Unique on the hub: include the cluster name. Bump the suffix to run the checks again ([below](#when-a-check-fails)).
    2.  Entries are ACM templates, so a Jinja `{{ }}` here is evaluated on the hub and fails the step. Keep Jinja in the job template, or write `{{ "{{" }}`.
    3.  `pending` after the launch, `successful` when the job ends. A failed or canceled job, or a rejected launch (bad token or host, unknown template), ends as `error` with the reason in `status.error_message`. If neither appears, check `status.message`, then `oc describe job -n ansible-automation-platform <name>`: a connection Secret without `host` and `token` leaves the runner pod in `CreateContainerConfigError`.

    ??? note "AAP outside the hub"
        Install the Resource Operator on the hub as ACM documents it: channel `stable-2.x-cluster-scoped` matching your AAP version, all namespaces ([ACM: Ansible integration](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/governance/policy-deployment#ansible-integration-grc)). The AnsibleJob and Secret can then live in any namespace, `host` is that AAP's gateway URL, and the playbook runs on AAP's execution nodes.

### When a check fails

A finished run never changes again. Fix the infrastructure, then either:

- Bump the name suffix (`infra-checks-ocp-aws-2`) and merge. The old object is no longer managed and nothing deletes it, `cleanup` included; delete it once you no longer need its logs.
- Delete the object (`oc delete pipelinerun -n precheck infra-checks-ocp-aws-1`). The step re-creates it within seconds.

Changing `spec` under the same name starts no run: Tekton refuses spec changes to a started PipelineRun and the Resource Operator never relaunches an AnsibleJob, so the step reports an update error: change values together with a new suffix. To build without checks, remove `install.precheck`; objects it created are no longer managed.

!!! warning "Set it per cluster, before the first build"
    - It is a list, and object names include the cluster name: set it in the fleet file or `values/clusters/<cluster>.yaml`, not a shared layer.
    - Adding or removing it on a built cluster runs nothing, but `cluster` and `ready` briefly show Pending while the hub re-creates them.
    - Under a [dry run](rollout.md#dry-run) the step creates nothing and stays NonCompliant.
    - The cluster's `revision` must include the release that added `install.precheck`; an older `lifecycle/` rejects the key and the render fails.
    - Whoever can merge to `fleet/` or `values/` can create any hub object this way, as with `install.manifests`. Protect those paths with CODEOWNERS.

## Watching a build

```sh
oc get policies.policy.open-cluster-management.io -n pstack present-lifecycle-<cluster>  # Compliant = built
oc get policies.policy.open-cluster-management.io -n pstack | grep <cluster>          # Day-2 elements, separate
```

`ready` reporting `Waiting for …` is normal until the install finishes. Per-step messages and fixes: [Troubleshooting](../reference/lifecycle.md#troubleshooting); what each step does per engine: [Policy chains](../reference/lifecycle.md#policy-chains).

| Engine | Progress | Typical time |
|---|---|---|
| `hive` | `oc get clusterdeployment -n <cluster>`<br>`oc logs -f -n <cluster> -l hive.openshift.io/install=true -c installer` | 45 min on AWS |
| `siteconfig` | `oc get clusterinstance,bmh,agentclusterinstall,agent -n <cluster>` | 1 h single node |
| `hypershift` | `oc get hostedcluster,nodepool -n <install.namespace>` (default `clusters`) | Varies with platform |

## When a build fails

| Engine | Failure shows as | Recover |
|---|---|---|
| `hive` | ClusterDeployment `ProvisionStopped=True`; Hive never retries (`installAttemptsLimit: 1`) | Start over |
| `siteconfig` | ClusterInstance `Provisioned` False; SiteConfig refuses spec changes during install | Start over |
| `hypershift` | Step message; HyperShift keeps reconciling | Fix a mutable value and merge; a [fixed-at-create](../reference/lifecycle.md#immutable-fields) one means start over |

To start over:

1. Set `state: absent`, keeping `install` and its layers, and merge ([Destroy](#destroy)).
2. Wait for `absent-lifecycle-<cluster>` to be Compliant.
3. Fix the values, remove `state` and merge. The guard finds nothing left, so the build starts fresh. On `hive` and `siteconfig`, `present-credentials-<cluster>` reports `because it is being terminated` until the old Namespace `<cluster>` is gone; it clears on its own.

## Upgrades

Bump `version`, and `channel` on a minor bump:

```diff
 # fleet/hcp-kubevirt.yaml
-version: 4.20.8
-channel: stable-4.20
+version: 4.21.2
+channel: stable-4.21
```

| Engine | How |
|---|---|
| `hive`, `siteconfig` | On the cluster, by the Day-2 [`upgrade`](upgrades.md#the-upgrade-element) element, like imported clusters. The hub keeps the install release image. |
| `hypershift` | From the hub: the HostedCluster moves to `<install.releaseRepository>:<version>-multi`, then each NodePool once the control plane reaches `version` ([rules](upgrades.md#hosted-control-planes)). `KubeVirt` pools replace VMs; others upgrade in place. Disconnected, `channel` needs `install.hostedCluster.spec.updateService` pointing at your OSUS, or the bump waits forever ([Hosted clusters](disconnected.md#hosted-clusters)). |

On `hypershift`, read the VERSION column of `oc get hostedcluster,nodepool -n <install.namespace>`. `present-lifecycle-<cluster>` is NonCompliant until the control plane and every NodePool reach `version`. A held downgrade, such as a reverted bump after the control plane moved, keeps it NonCompliant until `version` is back at or above the control plane's. `hypershift` and `hive` install the `-multi` payload and are multi-architecture; `siteconfig` installs `-x86_64`.

??? info "Minor upgrade blocked by `ClusterVersionUpgradeable=False`"
    HyperShift sets it on the HostedCluster when the guest reports a minor upgrade unsafe (for example, removed APIs still in use), and `present-ready` keeps waiting. Fix the cause if you can. To override, set this annotation to the exact release image; it forces only that image, so remove it afterwards:

    ```yaml
    install:
      hostedCluster:
        metadata:
          annotations:
            hypershift.openshift.io/force-upgrade-to: quay.io/openshift-release-dev/ocp-release:4.21.2-multi
    ```

## Scaling

`hypershift`: add a pool under `install.nodePools`, or change its `replicas`. `siteconfig`: add or remove workers under `install.siteconfig.nodes`. `hive`: scale MachineSets on the cluster (`oc scale machineset`, or the `infraNodes`/`storageNodes` elements).

### Removing a NodePool

Set `remove: true` on the pool. It works from any layer, so the fleet file can remove a pool a shared layer adds, like `workers` in `platforms/kubevirt.yaml`:

```yaml
install:
  nodePools:
    workers:
      remove: true
```

`present-cluster-<cluster>` deletes NodePool `<cluster>-<pool>`. On `KubeVirt` and `Agent`, HyperShift drains each node and deletes its machine (the VM, or the Agent binding), then the NodePool; `present-ready-<cluster>` waits until it is gone. Then delete the entry, unless a layer sets the pool. The cluster's `revision` must be a release that has `remove`; an older `lifecycle/` keeps the pool, and CI warns (POLICY055).

| You do | Result |
|---|---|
| Delete the entry, or rename the pool | The NodePool is no longer managed; its nodes keep running. CI warns (POLICY055). Restore the entry with `remove: true` |
| Delete the `remove: true` entry of a pool a layer sets | The hub creates the pool again from the layer. CI warns (POLICY055) |
| Clear `remove` while the pool drains | Too late: once the NodePool is gone, the next evaluation creates a new one |

!!! warning "A drain can block forever"
    `nodeDrainTimeout` and `nodeVolumeDetachTimeout` default to 0, which waits without limit, for example on a PodDisruptionBudget no other node can satisfy. Red Hat recommends setting both above 0 before scaling down ([Hosted control planes](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html-single/hosted_control_planes/index#scale-down-data-plane_hcp-machine-config)). HyperShift applies them to existing machines without replacing nodes ([HyperShift API](https://hypershift-docs.netlify.app/reference/api/#hypershift.openshift.io/v1beta1.NodePoolSpec)): set them under the pool first, then `remove: true` once they show on the NodePool.

On `Agent`, the Agents return to the InfraEnv unbound; boot them from the discovery image again before another cluster can use them. On `None`, HyperShift manages no machines, so deleting the NodePool leaves your workers running and joined: drain and delete their Nodes on the cluster (`oc adm drain <node> --ignore-daemonsets --delete-emptydir-data`, then `oc delete node <node>`), power them off, then set `remove: true`.

### Scaling SiteConfig workers

!!! note
    Red Hat documents this flow for `clusterType: SNO`. SiteConfig accepts the same changes on `HighlyAvailable`, but no doc covers it explicitly.

**Scale out.** Add a host with `role: worker`. The chart adds it to the ClusterInstance only after the install completes (so workers listed at create on a one-master cluster also join this way). Before merging, check that the `bmcCredential` Secret exists and the hub's admin kubeconfig Secret `<cluster>/<cluster>-admin-kubeconfig` still works ([update it](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/clusters/) if the API certificate changed). `present-ready-<cluster>` waits until the host's Agent reports `Done`.

**Scale in.** Set `remove: true` on the worker. Masters and arbiters cannot be removed.

```yaml
install:
  siteconfig:
    nodes:
      w0.bm-ha.dc1.example.com:
        role: worker
        bmcAddress: redfish-virtualmedia://10.20.0.24/redfish/v1/Systems/1
        bootMACAddress: "00:11:22:33:44:04"
        remove: true
```

`present-cluster-<cluster>` runs SiteConfig's documented scale-in, each write waiting for the previous one:

| Step | Written to the node | Waits for |
|---|---|---|
| 1 | `extraAnnotations` `remove-agent-and-node-on-delete` | The annotation on the BareMetalHost |
| 2 | `pruneManifests`: BareMetalHost, InfraEnv, NMStateConfig | BareMetalHost gone, SiteConfig done (`observedGeneration`) |
| 3 | Node dropped | |

BMAC (the BareMetal Agent Controller in assisted-service) drains the Node, deprovisions the host and removes the Agent and Node; follow it with `oc get bmh,agent -n <cluster>`. Cleaning is metadata only: data stays on the disks. Once `present-ready-<cluster>` is Compliant, delete the host's entry.

??? failure "What `present-cluster` refuses"
    | You do | Result |
    |---|---|
    | Delete a live node's entry, or rename it | Fails with `not install.siteconfig.nodes`: SiteConfig would accept the drop and delete nothing, stranding the BareMetalHost, Agent and Node. |
    | Add a master to a live cluster | Fails: `is a new master`. |
    | Clear `remove` before step 2 | Scale-in cancelled. |
    | Clear `remove` after step 2 | Fails: `cannot be cancelled`. |
    | `remove` on a worker still joining | Fails: `has not finished joining`. Its drain would loop until SiteConfig's 30-minute timeout pauses the ClusterInstance. |
    | `remove` on a worker whose Node you already deleted | Not detected: the hub cannot see spoke Nodes. The drain fails the same way, and the BareMetalHost's drain-status annotation shows `failed to drain node`. |

    For a worker that never joined, or whose Node is gone, finish the install or annotate its BareMetalHost so the drain gives up. BMAC honours this annotation, but no Red Hat doc covers it. The value is a Go duration counted from the first drain attempt. If the ClusterInstance already paused, also remove its paused annotation.

    ```sh
    oc annotate bmh <host> -n <cluster> bmac.agent-install.openshift.io/drain-timeout=5m
    ```

## Destroy

1. Set `state: absent` and merge. Change nothing else:

    ```diff
     # fleet/ocp-aws.yaml
     revision: main
     hub: acm-dc1
    +state: absent
    ```

    !!! danger "Keep `install` and its layers"
        The absent Policy finds the cluster's objects through `install.engine`. Without `install` and the `valueFiles` that set it, the engine falls back to `hypershift`: on a `hive` cluster the Policy detaches the ManagedCluster, "deletes" a HostedCluster that never existed and goes Compliant, while the ClusterDeployment and its cloud resources keep running. Deleting the fleet file after that orphans them. CI warns when the engine differs from the one the cluster was built with (POLICY055).

2. Wait for `oc get policies.policy.open-cluster-management.io -n pstack absent-lifecycle-<cluster>` to show Compliant. Deleting the fleet file earlier abandons the cluster mid-destroy.
3. Delete the fleet file and `values/clusters/<cluster>.yaml`. Until then the absent Policy keeps running and deletes its [`cleanup`](../reference/lifecycle.md#policy-chains) objects again if anything re-creates them. To build a new cluster under the same name instead, remove `state`.
4. If the cluster ran the `acs` element and you will re-create it under the same name, delete it in ACS first ([Re-register a cluster](../elements/acs.md#re-register-a-cluster), step 1).

| Engine | Left behind |
|---|---|
| `hive` | Nothing. Hive deprovisions the cloud resources or VMs, usually within 20 minutes. vSphere: the DNS records you created. |
| `siteconfig` | Hosts still running, disks not wiped. A worker scaled in is powered off with its disk metadata cleaned. |
| `hypershift` Agent | Agents return to the InfraEnv for the next cluster. |
| `hypershift` None | Your workers and their DNS. |
| All | The credential Secret. |

## Abandon

Abandoning stops lifecycle without destroying the cluster ([Destroy and abandon](../concepts/lifecycle.md#destroy-and-abandon)):

| You do | Lifecycle | Day-2 |
|---|---|---|
| Remove `hub`, `state` and `install` together | Abandoned | Keeps its Applications and Policies |
| Delete the fleet file | Abandoned | Its Applications and Policies are deleted too ([Removal and pruning](../concepts/removal.md)) |

CI warns on both (POLICY055), so a reviewer sees that the merge abandons the cluster. `state` or `install` left in the fleet file without `hub` fails CI (POLICY050); layers in `valueFiles` that set `install` can stay, since nothing reads them without `hub`. To re-adopt, restore the keys or file with the same `install`: the root object still carries the [ownership marker](../concepts/lifecycle.md#ownership).

Deleting ApplicationSet `policystack-install` or Application `policystack` abandons nothing: neither cascades ([What Argo CD never deletes](../reference/install.md#what-argo-cd-never-deletes)). Deleting `policystack-lifecycle` abandons every cluster the hub built; while Application `policystack` exists it recreates the ApplicationSet, and the recreated Applications re-adopt the clusters through the marker.

!!! warning "Changing `hub`"
    Moving a cluster between hubs is not supported. Changing `hub` abandons the cluster on the old hub, which keeps running it, and the new hub's guard finds no root object, so it builds a second, same-named cluster. It only takes over a root object restored or migrated onto it with the marker. Destroy the cluster on the old hub first. CI warns on a PR that changes `hub` (POLICY055). ACS: run steps 2-3 of [Re-register a cluster](../elements/acs.md#re-register-a-cluster) after a move.

## Hub disaster recovery

A DR hub takes over the `hubName` of the hub it replaces ([The hub](../concepts/architecture.md#the-hub)). ACM backup excludes PolicyStack's ApplicationSets and Applications (`velero.io/exclude-from-backup`), so a passive hub builds nothing. Do not install PolicyStack on it before takeover: with the same `hubName` and no root objects yet, it would build a second copy of every cluster. To take over:

1. Make sure the old hub stays down, or delete its ApplicationSets, `policystack-install` first ([Teardown](../reference/install.md#teardown)): `oc delete applicationset policystack-install -n openshift-gitops --cascade=foreground`, then `oc delete applicationset -n openshift-gitops policystack policystack-lifecycle`.
2. Run the ACM activation restore with `veleroManagedClustersBackupName: latest` ([Business continuity](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/business_continuity/)). ClusterDeployments, ClusterInstances and ManagedClusters come back with their annotations.
3. `hypershift`: restore the HostedClusters with the OADP procedure in [Hosted control planes](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/hosted_control_planes/). ACM backup does not include them, and without them the hub builds new, empty control planes.
4. Create the repository Secret if your repository is private (ACM backup doesn't include it), then run the bootstrap command ([Install PolicyStack](../start/install.md#install-policystack)) with the old hub's `hubName`. No fleet edits: the restored root objects carry the marker, so the new hub owns them.

!!! danger "If the old hub comes back"
    Its Application `policystack` recreates any ApplicationSet you delete there, and the recreated lifecycle Applications re-adopt the clusters through the marker: two hubs then act on the same clusters. On the old hub, delete `policystack-install` first (`--cascade=foreground`, as above), then its other ApplicationSets.
