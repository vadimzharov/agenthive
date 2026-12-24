# Put an app on a URL

Ask an agent for a website or an app, and get a link that other people can open.
The agent builds it, runs it on your cluster and gives it an address such as
`https://photos.example.com`.

It uses the [Kubernetes sandbox](capabilities/k8s-sandbox.md): a namespace that
belongs to one agent, where it can deploy what it needs. The steps are:

1. [Check what you need](#what-you-need) with your admin.
2. [Create the agent](#1-create-the-agent) with the sandbox.
3. [Ask for the app](#2-ask-for-the-app), with the address you want.
4. [Open it](#3-open-it-and-ask-for-changes) and ask for changes.

**Only want to show a page or a file?** Use
[Web share](external-urls.md#share-pages-and-files) instead. The agent puts files in a
folder and gives you a password-protected link, with nothing to deploy.

## What you need {#what-you-need}

An admin usually sets these up once for everyone:

| What | Why |
|---|---|
| **The Kubernetes sandbox capability** | The agent deploys the app there. Only admins can add it, unless they allow it for everyone. |
| **An ingress controller** in the cluster, and its **ingress class** name, such as `nginx` | It receives visitors and passes them to the app. The agent can't look up the class name, so you need to tell it. A Gateway works too: you need its name, namespace and listener. |
| **A DNS name** that points to the ingress controller | It's the app's address. With a wildcard name such as `*.apps.example.com`, every app can have its own address without more DNS work. |
| **A certificate**, for `https://` | Ask how certificates are made in your cluster. With cert-manager, you need the issuer's name. |

You may also need an image registry. See
[Apps that need their own image](#apps-that-need-their-own-image).

## 1. Create the agent {#1-create-the-agent}

[Create a persistent agent](create-agent.md) with:

- **A repository** for the app, so the code and the deployment files outlive the
  agent. It can be empty.
- **Kubernetes sandbox**, on the **Capabilities** step. It needs the **Toolbox**.
- **Browser**, if you want the agent to look at the app and click through it.

## 2. Ask for the app {#2-ask-for-the-app}

Describe the app, and give the agent the details it can't find out itself. Replace
the names in this example with yours:

```text
Create a website for my photography portfolio in this repo, with a gallery
and a contact page.

Deploy it to your Kubernetes sandbox and expose it with an Ingress:
- Host: photos.apps.example.com
- Ingress class: nginx (set it in ingressClassName)
- HTTPS: cert-manager, ClusterIssuer "letsencrypt"

The sandbox blocks incoming traffic by default. Add a NetworkPolicy that
allows traffic to the app's own port only. Don't change the policies that
are already there.

Use a public image that runs as a non-root user. Commit the Kubernetes
manifests to the repo. Open the address to check that it works, then send me
the link.
```

Without certificates, leave out the HTTPS line and use an `http://` address.

**If your cluster uses the Gateway API** instead of an ingress controller, replace the
part about the Ingress with this one. The agent first needs a
[permission set](#for-admins) from your admin.

```text
Deploy it to your Kubernetes sandbox and expose it with a Gateway API HTTPRoute:
- Host: photos.apps.example.com
- Gateway: my-gateway in the namespace gateway-system, listener https
- HTTPS: the Gateway already has a certificate for this host
```

**Why the prompt mentions a NetworkPolicy:** a sandbox accepts connections only from
its own agent and from itself. Without that rule, the app runs but its address
doesn't answer. If your admin has already
[let the ingress controller in](#for-admins), you can leave that paragraph out.

## 3. Open it and ask for changes {#3-open-it-and-ask-for-changes}

Open the link the agent sends you. To change something, ask as you would in any
session:

```text
Make the gallery three columns wide and add a dark theme. Update the
running site and check it.
```

Need a database? Ask for one. The agent can run it in the same sandbox, next to the
app.

## Who can open it

**Anyone who can reach the address can open the app.** AgentHive doesn't add a
password, as it does for an agent's own [external URLs](external-urls.md). If the
address is reachable from the internet, so is the app.

If it isn't meant for everyone, say so in the prompt: ask for a login page, or for
password protection at the ingress controller if yours supports it. Check it yourself
in a private browser window before you share the link.

## Apps that need their own image {#apps-that-need-their-own-image}

A simple website can run in a public web server image. An app with its own code
usually needs an image of its own:

1. Add **Docker build (BuildKit)** to the agent, so it can build images.
2. In its **Configure**, pick a registry credential, so it can push them.
3. Tell the agent which registry to use, for example
   `registry.example.com/team/photos`.

If images in that registry are private, also ask the agent to create an image pull
secret in the sandbox from its registry login.

**The Container registry capability doesn't work for this.** Only the agent and its
builds can reach that registry. The cluster can't start apps from it.

## How long it lives

| What you do | What happens to the app |
|---|---|
| **Stop** the agent | The app stops too, and its address stops answering. The **Stop** dialog lists what is stopped and what keeps running. |
| **Start** the agent | The app starts again. |
| **Delete** the agent, or remove its **Kubernetes sandbox** capability | The sandbox is deleted with the app and its data, unless an admin chose to keep sandboxes. |

The sandbox is for building, testing and showing things. To keep an app for good,
deploy it from the repository to a namespace of its own. That's why the prompt asks
the agent to commit the manifests.

## Troubleshooting

Start by telling the agent what you see. It can read the app's logs and events and
usually fixes the problem itself.

| What you see | Likely cause |
|---|---|
| The browser can't find the address | The DNS name doesn't point to the ingress controller. |
| `404` from the ingress controller | The host or the ingress class in the Ingress is wrong. |
| `502`, `503` or `504`, or the page never loads | The app isn't running, or incoming traffic is blocked. Ask the agent to check its NetworkPolicy. |
| `violates PodSecurity` in the agent's output | The image or its settings need root. Ask for an image that runs as a non-root user. |
| `ImagePullBackOff` | The cluster can't download the image: a wrong name, or a private registry without an image pull secret. |
| `exceeded quota` | The sandbox is full. Ask the agent to clean up, or ask an admin for a [larger quota](capabilities/k8s-sandbox.md#fleet-settings). |
| The app can't reach another service | Your admin may [restrict outgoing connections](../admin/network.md#agent-egress-presets). The app gets the same rules as its agent. |

## For admins {#for-admins}

- **Let users add the sandbox themselves**, if you want to, under **What users may
  set** in **Settings**. It's off by default.
- **Let the ingress controller reach sandboxes.** Add it under **Ingress peers** on
  the **Network** page. A new agent's sandbox then accepts it, and nobody needs the
  NetworkPolicy part of the prompt. Existing sandboxes receive saved peer changes
  immediately. This works in every mode, including **Open**.
- **Cilium's Gateway or ingress** can't be listed as a peer. Use
  [**Restricted with Cilium**](../admin/network.md#ciliums-gateway-api), which needs
  sign-in to be on.
- **With the Gateway API,** agents can't create routes by default. Create a
  [permission set](../admin/settings.md#sandbox-permissions) for `httproutes` and
  attach it to the agent, or create the HTTPRoute for the app yourself.
- **An agent can ask for any host name.** Kubernetes doesn't tie host names to
  namespaces, so an agent with a sandbox could claim a name that belongs to another
  app. Give the sandbox to people you trust with that, or limit host names with an
  admission policy.
