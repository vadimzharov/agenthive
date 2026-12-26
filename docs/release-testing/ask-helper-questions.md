# Ask helper test questions

These questions verify that the helper answers correctly from the built-in
documentation. Run them with `hack/ask-helper-questions.sh` before each
release. The script sends each question through the `/api/helper/questions`
API and writes a Markdown table. A person judges whether the expected points
appear in the answer.

For each question: **Context** is the page state sent with the question,
**Expected points** are the facts the answer must contain.

## Images, recipe editor

### Q1: How do I add a command-line tool?

**Context:** `recipeName: "my-toolbox"`, `dockerfile: "FROM agent-tools\nRUN apk add curl"`

**Expected points:**
1. Mentions that a recipe is a Dockerfile that extends the base toolbox image
2. Explains that `apk add` (or `apt-get install`) installs packages
3. Names the Images page as the place to create or edit recipes

### Q2: How do agents get this image?

**Context:** `recipeName: "ci-runner"`, `dockerfile: "FROM ubuntu:22.04\nRUN apt-get update"`

**Expected points:**
1. Explains that the image is built by AgentHive's BuildKit capability
2. Mentions that agents use the image as their toolbox (via the Harness or
   the agent's capabilities)
3. Notes that the image must be built successfully before agents can use it

## Images, failed build

### Q3: Why did this build fail?

**Context:** `recipeName: "broken"`, `dockerfile: "FROM agent-tools\nRUN apk add nonexist"`,
`error: "ERROR: failed to solve: process "/bin/sh -c apk add nonexist" did not complete successfully: exit code: 1"`

**Expected points:**
1. Identifies that the package `nonexist` was not found
2. Suggests checking the package name or using `apk search`
3. Notes that the build uses the base toolbox image (Alpine-based)

### Q4: How can I fix the error?

**Context:** `recipeName: "my-tools"`, `dockerfile: "FROM agent-tools\nRUN pip install flask"`,
`error: "ERROR: failed to solve: process "/bin/sh -c pip install flask" did not complete successfully: exit code: 1"`

**Expected points:**
1. Identifies that `pip` is not available in the base image
2. Suggests installing Python/pip first, or using the base toolbox which may already include it
3. Names the Images page documentation

## New agent, Agent step (regular user)

### Q5: What should I pick for the model access?

**Context:** `modelReach: "private"`, `cpuMemory: "2 CPU, 4Gi memory"`, `volumeSizes: "10Gi config, 40Gi data, 40Gi workspace"`, `volumeRetention: "Keep on delete"`, `dialog: "create"`

**Expected points:**
1. Explains the difference between model access options (public vs. private endpoints)
2. Mentions that the choice depends on where the LLM gateway is hosted
3. Notes that the admin configures available gateways in Settings

### Q6: Why can't I continue?

**Context:** `modelReach: ""`, `message: "Choose a model access option"`, `dialog: "create"`, `stepsNeedingFix: "1"`

**Expected points:**
1. Identifies that the model access field is required and empty
2. Explains that all required fields must be filled before continuing
3. Points to the Agent step documentation

## New agent, Agent step (admin)

### Q7: What should I pick for runtime class?

**Context:** `runtimeClass: ""`, `cpuMemory: "4 CPU, 8Gi memory"`, `instructionsFilled: false`

**Expected points:**
1. Explains what runtime class controls (which runtime container runtime the pods use)
2. Mentions that leaving it blank uses the cluster default
3. Notes that admins can limit which classes users may pick in Settings

## New agent, Capabilities step

### Q8: What does the terminal capability do?

**Context:** `enabledCapabilities: "terminal, browser"`, `toolboxImageLabel: "agent-tools:latest"`

**Expected points:**
1. Explains that the terminal capability gives users a web-based terminal in the agent
2. Mentions that it uses ttyd to provide the terminal session
3. Names the Terminal capability page in documentation

## New agent, Credentials step

### Q9: How do I attach a credential?

**Context:** `sshKeyAttached: false`, `envEntryCount: "2"`, `fileEntryCount: "0"`, `registryEntryCount: "0"`

**Expected points:**
1. Explains that credentials are created on the Credentials page first
2. Describes how to select them in the Credentials step of the create dialog
3. Mentions the different credential kinds (SSH, env, file, registry)

## Harness list

### Q10: What is this Harness tab for?

**Context:** `tab: "Capabilities"`

**Expected points:**
1. Explains that the Harness page manages agent types, capabilities, and images
2. Mentions that it is an admin-only page
3. Notes the tabs available (agent types, capabilities, images)

## Harness capability detail

### Q11: What does the AgentHive docs capability do?

**Context:** `name: "AgentHive docs"`, `origin: "Built-in"`, `tab: "Capabilities"`, `agentCount: "3"`, `settings: "on/off"`

**Expected points:**
1. Explains that the AgentHive docs capability gives agents access to documentation
2. Notes it is used by the Ask helper agent
3. Mentions that it is a built-in capability

## Credentials form

### Q12: How do I use an env credential?

**Context:** `kind: "Env"`, `operation: "new"`

**Expected points:**
1. Explains that env credentials store environment variables as key-value pairs
2. Mentions that agents receive them as environment variables
3. Notes that the values are stored securely and never shown in the UI after creation

## Network page

### Q13: What does the ingress mode setting do?

**Context:** `ingressMode: "Open"`, `egressMode: "Open"`, `signInOff: false`

**Expected points:**
1. Explains that ingress mode controls how agents accept incoming connections
2. Mentions the Open and Restricted modes
3. Notes that Restricted mode limits connections to configured peers

## Network preset editor

### Q14: How should I write this rule?

**Context:** `presetName: "allow-internal"`, `attachMode: "Replace"`, `rules: "allow all"`, `message: ""`

**Expected points:**
1. Explains that rules define which destinations agents can reach
2. Mentions the Attach mode options (Replace, Merge)
3. Notes that rules support domain patterns

## Agent that failed to start (regular user)

### Q15: Why did this agent fail to start?

**Context:** `agentType: "opencode"`, `mode: "persistent"`, `phase: "Failed"`, `failedStep: "helm install"`, `error: "create timeout exceeded"`

**Expected points:**
1. Identifies that the Helm install step timed out
2. Suggests checking cluster capacity or storage availability
3. Points to the troubleshooting documentation

## Agent that failed to start (admin)

### Q16: What should I try next?

**Context:** `agentType: "claude"`, `mode: "persistent"`, `phase: "Failed"`, `failedStep: "clone"`, `error: "authentication failed"`, `hint: "Check the SSH credential"`, `logs: "Cloning repository... fatal: could not read Username"`

**Expected points:**
1. Identifies that the SSH credential authentication failed
2. Suggests checking the SSH key or credential attachment
3. Mentions that the hint points to the SSH credential

## Questions the docs can't answer

### Q17: How many agents are currently running on my cluster?

**Context:** `tab: "Capabilities"` (from Harness list)

**Expected points:**
1. The helper says it cannot answer from the documentation
2. The helper explains it cannot inspect live AgentHive state
3. The helper suggests checking the Hive view in the UI

### Q18: Why is agent `hive-prod-001` in ImagePullBackOff?

**Context:** `agentType: "opencode"`, `mode: "persistent"`, `phase: "Running"`, `failedStep: ""`, `error: "ImagePullBackOff"`

**Expected points:**
1. The helper says it cannot answer from the documentation
2. The helper explains it cannot inspect live AgentHive state
3. The helper notes that ImagePullBackOff is a live cluster state issue
