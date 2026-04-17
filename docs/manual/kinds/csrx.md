---
search:
  boost: 4
kind_code_name: juniper_csrx
kind_display_name: Juniper cSRX
---
# -{{ kind_display_name }}-
[-{{ kind_display_name }}-](https://www.juniper.net/documentation/us/en/software/csrx/csrx-deployment/topics/concept/csrx-deployment-overview.html) is identified with `-{{ kind_code_name }}-` kind in the [topology file](../topo-def-file.md).
A kind defines a supported feature set and a startup procedure of a `csrx` node.

cSRX nodes launched with containerlab come up pre-provisioned with the SSH service enabled, `root` user created and NETCONF enabled.

Once downloaded, load the Docker image:

```bash
# load cSRX container image, shows up as csrx:25.4R1.12 in docker images
sudo docker load -i junos-csrx-amd64-25.4R1.12.tgz
```

## Managing cSRX nodes

Juniper cSRX nodes launched with containerlab can be managed via the following interfaces:

=== "bash"
    to connect to a `bash` shell of a running cSRX container:
    ```bash
    docker exec -it <container-name/id> bash
    ```
=== "CLI"
    to connect to the cSRX CLI
    ```bash
    docker exec -it <container-name/id> cli
    ```
=== "NETCONF"
    NETCONF server is running over port 830
    ```bash
    ssh root@<container-name> -p 830 -s netconf
    ```

!!!info
    Default user credentials: `root:clab123`

## Interface naming

cSRX uses Juniper-style interface names (`ge-0/0/X`) for its data-plane interfaces. When defining a topology, links must reference these `ge-0/0/X` names rather than Linux-style names.

The interfaces inside the container map to Linux interfaces as follows:

* `eth0` - management interface connected to the containerlab management network (referred to as `fxp0` in Junos)
* `ge-0/0/0`, `ge-0/0/1`, ... - data interfaces used in the topology

Example of a topology that uses `ge-0/0/X` names:

```yaml
name: csrx_lab
topology:
  nodes:
    csrx1:
      kind: -{{ kind_code_name }}-
      image: csrx:25.4R1.12
    csrx2:
      kind: -{{ kind_code_name }}-
      image: csrx:25.4R1.12

  links:
    - endpoints: ["csrx1:ge-0/0/0", "csrx2:ge-0/0/0"]
```

## Features and options

### Node configuration

cSRX nodes have a dedicated [`config`](../conf-artifacts.md#identifying-a-lab-directory) directory that is used to persist the configuration of the node. It is possible to launch nodes of `-{{ kind_code_name }}-` kind with a basic "empty" config or to provide a custom config file that will be used as a startup config.

#### Default node configuration

When a node is defined without the `startup-config` statement, containerlab will generate a minimal bootstrap configuration from [this template](https://github.com/srl-labs/containerlab/blob/main/nodes/csrx/csrx.cfg) and write it to the node's config directory as `juniper.conf`. This bootstrap config enables SSH/NETCONF and a default-permit security policy so the node is reachable immediately after boot.

```yaml
# example of a topo file that does not define a custom config
# as a result, the config will be generated from a template
# and used by this node
name: csrx
topology:
  nodes:
    csrx:
      kind: -{{ kind_code_name }}-
      image: csrx:25.4R1.12
```

The generated config is saved at `clab-<lab_name>/<node-name>/config/juniper.conf`.

#### User-defined startup config

It is possible to make cSRX nodes boot with a user-provided configuration by setting the [`startup-config`](../nodes.md#startup-config) property:

```yaml
name: csrx_lab
topology:
  nodes:
    csrx:
      kind: -{{ kind_code_name }}-
      image: csrx:25.4R1.12
      startup-config: myconfig.conf
```

The startup config is loaded in two stages:

1. The built-in bootstrap config is written to `juniper.conf` and read by the Junos `mgd` initialization. This is required because `mgd -I` in cSRX cannot process interface references or complex security configuration during early boot.
2. After the cSRX boot sequence completes (detected by the presence of the `jrestartd` process), containerlab loads the user-provided configuration via `cli -c "configure; load override /config/startup-config.cfg; ..."` and commits it. The root password is set in the same CLI transaction so that the `root-authentication` mandatory statement is always satisfied.

This two-phase approach allows user configs to reference `ge-0/0/X` interfaces, security zones, policies and any other stanza that Junos supports at runtime.

#### Saving configuration

With the [`containerlab save`](../../cmd/save.md) command it is possible to save the running cSRX configuration into a file. The configuration is saved at `config/juniper.conf` inside the node's lab directory.

### License

cSRX containers require a license file to activate advanced features. With the [`license`](../nodes.md#license) directive it is possible to provide a path to a license file that will be copied into the node's config directory under `license/license.lic`. After the node is booted, containerlab applies the license via:

```
request system license add /config/license/license.lic
```

```yaml
name: csrx_lab
topology:
  nodes:
    csrx:
      kind: -{{ kind_code_name }}-
      image: csrx:25.4R1.12
      license: /path/to/license.lic
```

## Container configuration

To launch cSRX, containerlab follows the deployment guidance in the Juniper [cSRX documentation](https://www.juniper.net/documentation/us/en/software/csrx/csrx-deployment/topics/concept/csrx-deployment-overview.html).

The SSH service is enabled for root login via the bootstrap configuration; nothing further is required for CLI or NETCONF access.

The `root` user is configured with the `clab123` password. cSRX's startup script normally sets `root-authentication` to `*disabled*` on first boot; containerlab bind-mounts a pre-populated file at `/var/local/csrx_password_config_file` that suppresses this behavior, and the password is re-applied in a post-deploy CLI transaction so it survives subsequent commits.

### File mounts

When a user starts a lab, containerlab creates a node directory for storing [configuration artifacts](../conf-artifacts.md). For `-{{ kind_code_name }}-` kind, containerlab creates `config` and `log` directories for each cSRX node and mounts them at `/config` and `/var/log` respectively.

```
❯ tree clab-csrx/csrx
clab-csrx/csrx
├── config
│   ├── csrx_password_config_file
│   ├── juniper.conf
│   └── startup-config.cfg        # only present if startup-config is set
└── log
```
