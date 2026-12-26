# Image URL to use all building/pushing image targets
IMG ?= controller:latest
# YEAR defines the year value used for substituting the YEAR placeholder in the boilerplate header.
YEAR ?= $(shell date +%Y)

# Get the currently used golang install path (in GOPATH/bin, unless GOBIN is set)
ifeq (,$(shell go env GOBIN))
GOBIN=$(shell go env GOPATH)/bin
else
GOBIN=$(shell go env GOBIN)
endif

# CONTAINER_TOOL defines the container tool to be used for building images.
# Be aware that the target commands are only tested with Docker which is
# scaffolded by default. However, you might want to replace it to use other
# tools. (i.e. podman)
CONTAINER_TOOL ?= docker

# Setting SHELL to bash allows bash commands to be executed by recipes.
# Options are set to exit when a recipe line exits non-zero or a piped command fails.
SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

.PHONY: all
all: build

##@ General

# The help target prints out all targets with their descriptions organized
# beneath their categories. The categories are represented by '##@' and the
# target descriptions by '##'. The awk command is responsible for reading the
# entire set of makefiles included in this invocation, looking for lines of the
# file as xyz: ## something, and then pretty-format the target and help. Then,
# if there's a line with ##@ something, that gets pretty-printed as a category.
# More info on the usage of ANSI control characters for terminal formatting:
# https://en.wikipedia.org/wiki/ANSI_escape_code#SGR_parameters
# More info on the awk command:
# http://linuxcommand.org/lc3_adv_awk.php

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Development

.PHONY: manifests
manifests: controller-gen ## Generate WebhookConfiguration, ClusterRole and CustomResourceDefinition objects.
	"$(CONTROLLER_GEN)" rbac:roleName=manager-role crd webhook paths="./..." output:crd:artifacts:config=config/crd/bases

.PHONY: generate
generate: controller-gen ## Generate code containing DeepCopy, DeepCopyInto, and DeepCopyObject method implementations.
	"$(CONTROLLER_GEN)" object:headerFile="hack/boilerplate.go.txt",year=$(YEAR) paths="./..."

.PHONY: fmt
fmt: ## Run go fmt against code.
	go fmt ./...

.PHONY: vet
vet: ## Run go vet against code.
	go vet ./...

.PHONY: test
test: manifests generate fmt vet setup-envtest ## Run tests.
	KUBEBUILDER_ASSETS="$(shell "$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path)" go test $$(go list ./... | grep -v /e2e) -coverprofile cover.out

# TODO(user): To use a different vendor for e2e tests, modify the setup under 'tests/e2e'.
# The default setup assumes Kind is pre-installed and builds/loads the Manager Docker image locally.
# kubectl kuberc is disabled by default for test isolation; enable with:
# - KUBECTL_KUBERC=true
# CertManager is installed by default; skip with:
# - CERT_MANAGER_INSTALL_SKIP=true
KIND_CLUSTER ?= neuroops-test-e2e

.PHONY: setup-test-e2e
setup-test-e2e: ## Set up a Kind cluster for e2e tests if it does not exist
	@command -v $(KIND) >/dev/null 2>&1 || { \
		echo "Kind is not installed. Please install Kind manually."; \
		exit 1; \
	}
	@case "$$($(KIND) get clusters)" in \
		*"$(KIND_CLUSTER)"*) \
			echo "Kind cluster '$(KIND_CLUSTER)' already exists. Skipping creation." ;; \
		*) \
			echo "Creating Kind cluster '$(KIND_CLUSTER)'..."; \
			$(KIND) create cluster --name $(KIND_CLUSTER) ;; \
	esac

.PHONY: test-e2e
test-e2e: setup-test-e2e manifests generate fmt vet ## Run the e2e tests. Expected an isolated environment using Kind.
	KIND=$(KIND) KIND_CLUSTER=$(KIND_CLUSTER) go test -tags=e2e ./test/e2e/ -v -ginkgo.v
	$(MAKE) cleanup-test-e2e

.PHONY: cleanup-test-e2e
cleanup-test-e2e: ## Tear down the Kind cluster used for e2e tests
	@$(KIND) delete cluster --name $(KIND_CLUSTER)

.PHONY: lint
lint: golangci-lint ## Run golangci-lint linter
	"$(GOLANGCI_LINT)" run

.PHONY: lint-fix
lint-fix: golangci-lint ## Run golangci-lint linter and perform fixes
	"$(GOLANGCI_LINT)" run --fix

.PHONY: lint-config
lint-config: golangci-lint ## Verify golangci-lint linter configuration
	"$(GOLANGCI_LINT)" config verify

##@ Helm

HELM ?= helm
CHART ?= charts/neuroops

.PHONY: helm-sync
helm-sync: manifests ## Copy the generated CRDs and the Grafana dashboard into the chart.
	cp config/crd/bases/*.yaml $(CHART)/crds/
	cp config/grafana/neuroops-operator-dashboard.json $(CHART)/dashboards/

.PHONY: helm-lint
helm-lint: helm-sync ## Lint and render the operator chart.
	$(HELM) lint $(CHART)
	$(HELM) template neuroops $(CHART) -n neuroops-system > /dev/null

.PHONY: helm-kind
helm-kind: ## Build the image, load it into kind and install the chart (cluster: KIND_DEV_CLUSTER).
	$(MAKE) docker-build IMG=neuroops:dev
	$(KIND) load docker-image neuroops:dev --name $(KIND_DEV_CLUSTER)
	$(HELM) upgrade --install neuroops $(CHART) -n neuroops-system --create-namespace \
		--set image.repository=neuroops --set image.tag=dev --set image.pullPolicy=Never --wait

##@ AWS (Terraform)

AWS_REGION ?= us-east-1
TF ?= terraform
# Evaluated only when a target uses them, so other targets never call AWS.
AWS_ACCOUNT = $(shell aws sts get-caller-identity --query Account --output text)
TF_STATE_BUCKET = neuroops-tfstate-$(AWS_ACCOUNT)
DEMO_CLUSTER ?= neuroops-demo

.PHONY: tf-bootstrap
tf-bootstrap: ## Create the S3 bucket for Terraform state (once).
	$(TF) -chdir=terraform/bootstrap init
	$(TF) -chdir=terraform/bootstrap apply

.PHONY: tf-global
tf-global: ## Budget alerts, ECR and GitHub OIDC roles (BUDGET_EMAIL=you@example.com).
	@test -n "$(BUDGET_EMAIL)" || { echo "Set BUDGET_EMAIL=you@example.com"; exit 1; }
	$(TF) -chdir=terraform/envs/global init -backend-config=bucket=$(TF_STATE_BUCKET)
	$(TF) -chdir=terraform/envs/global apply -var budget_email=$(BUDGET_EMAIL)

# If the kill switch deleted the cluster, Terraform state still lists the
# Helm releases and cannot reach them: forget them, the cluster is gone anyway.
define forget_helm_if_cluster_gone
	@aws eks describe-cluster --name $(DEMO_CLUSTER) --region $(AWS_REGION) >/dev/null 2>&1 || \
		$(TF) -chdir=terraform/envs/demo state rm module.argocd >/dev/null 2>&1 || true
endef

# Terraform does not know the nodes Karpenter launched. Remove them first, or they
# would keep running and block the deletion of the VPC. Argo CD is paused, because
# it would create the NodePool again.
define remove_karpenter_nodes
	@k="kubectl --context $(DEMO_CLUSTER) --request-timeout=10s"; \
	if $$k get nodepools >/dev/null 2>&1; then \
		$$k scale statefulset argocd-application-controller -n argocd --replicas=0 >/dev/null || true; \
		echo "Removing the Karpenter nodes..."; \
		kubectl --context $(DEMO_CLUSTER) delete nodepools --all --timeout=120s || true; \
	fi
	@ids=$$(aws ec2 describe-instances --region $(AWS_REGION) --no-cli-pager --output text \
		--filters Name=tag-key,Values=karpenter.sh/nodepool Name=tag:Lifecycle,Values=ephemeral \
			Name=instance-state-name,Values=pending,running,stopping,stopped \
		--query 'Reservations[].Instances[].InstanceId'); \
	if [ -n "$$ids" ]; then \
		aws ec2 terminate-instances --region $(AWS_REGION) --no-cli-pager --instance-ids $$ids >/dev/null && \
		aws ec2 wait instance-terminated --region $(AWS_REGION) --instance-ids $$ids && echo "Terminated: $$ids"; \
	fi
endef

.PHONY: up
up: ## Create the demo VPC + EKS cluster + Argo CD (about 0.16 USD/h), then write the kubeconfig.
	$(TF) -chdir=terraform/envs/demo init -backend-config=bucket=$(TF_STATE_BUCKET)
	$(forget_helm_if_cluster_gone)
	@$(MAKE) --no-print-directory access
	@MYIP=$$(curl -fsS https://checkip.amazonaws.com) && echo "API access limited to $$MYIP/32" && \
		start=$$(date +%s) && \
		$(TF) -chdir=terraform/envs/demo apply -auto-approve -var 'admin_cidrs=["'$$MYIP'/32"]' && \
		echo "make up took $$(( $$(date +%s) - start ))s"
	$(MAKE) kubeconfig
	kubectl get nodes -o wide
	@echo "Argo CD is syncing the platform from Git (about 5 min): make gitops-status"

.PHONY: down
down: ## Destroy the demo cluster: nothing billable left.
	$(TF) -chdir=terraform/envs/demo init -backend-config=bucket=$(TF_STATE_BUCKET)
	$(forget_helm_if_cluster_gone)
	@$(MAKE) --no-print-directory access
	$(remove_karpenter_nodes)
	@start=$$(date +%s) && \
		$(TF) -chdir=terraform/envs/demo destroy -auto-approve -var 'admin_cidrs=["0.0.0.0/32"]' && \
		echo "make down took $$(( $$(date +%s) - start ))s"

.PHONY: kubeconfig
kubeconfig: ## Point kubectl at the demo EKS cluster.
	aws eks update-kubeconfig --name $(DEMO_CLUSTER) --region $(AWS_REGION) --alias $(DEMO_CLUSTER)

.PHONY: local-gitops
local-gitops: ## Minikube with Argo CD: sync the monitoring stack and the demo app (no AWS, no External Secrets).
	-kubectl delete application neuroops -n argocd --ignore-not-found
	kubectl apply -n argocd -f argocd/apps/kube-prometheus-stack.yaml -f argocd/apps/loki.yaml \
		-f argocd/apps/tempo.yaml -f argocd/apps/alloy.yaml -f argocd/apps/demo-app-staging.yaml
	@echo "Slack webhook on minikube: kubectl create secret generic slack-webhook -n neuroops-staging --from-literal=url=..."

.PHONY: release
release: ## Tag and push a release: make release VERSION=v0.9.0 (release.yml builds, signs and publishes).
	@test -n "$(VERSION)" || { echo "usage: make release VERSION=v0.9.0"; exit 1; }
	@echo "$(VERSION)" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$$' || { echo "VERSION must look like v0.9.0"; exit 1; }
	@# GitHub skips every push workflow, tags included, when the commit message
	@# has [skip ci] (the gitops bot's commits): tag the last commit without it.
	@commit=$$(git log -1 --format=%H --invert-grep --grep='\[skip ci\]' origin/main) && \
		echo "tagging $$(git log -1 --format='%h %s' $$commit)" && \
		git tag -a "$(VERSION)" "$$commit" -m "NeuroOps $(VERSION)"
	git push origin "$(VERSION)"

.PHONY: dora-run
dora-run: ## Run the DORA exporter locally on :9101 (GITHUB_TOKEN optional, raises the API rate limit).
	go run ./cmd/dora-exporter

.PHONY: eval
eval: ## Send the recorded incidents to the real AI model (Bedrock, about 0.02 USD) and write docs/ai-eval.md.
	@eval "$$(aws configure export-credentials --format env)" && \
	NEUROOPS_EVAL=1 NEUROOPS_EVAL_REPORT="$(CURDIR)/docs/ai-eval.md" \
	NEUROOPS_AI_PROVIDER=$${NEUROOPS_AI_PROVIDER:-bedrock} NEUROOPS_AI_REGION=$(AWS_REGION) \
	NEUROOPS_AI_MODEL=$${NEUROOPS_AI_MODEL:-us.amazon.nova-2-lite-v1:0} \
	NEUROOPS_AI_INPUT_USD=0.33 NEUROOPS_AI_OUTPUT_USD=2.75 \
	go test ./pkg/ai -run TestEval -count=1 -v

OLLAMA_MODEL ?= qwen2.5:7b

.PHONY: eval-ollama
eval-ollama: ## Same evaluation with a local model: needs Ollama running (ollama pull $(OLLAMA_MODEL)). Free, no AWS.
	@curl -fsS -m 5 http://localhost:11434/api/tags | grep -q '"$(OLLAMA_MODEL)' || { \
		echo "Start Ollama, then: ollama pull $(OLLAMA_MODEL)"; exit 1; }
	NEUROOPS_EVAL=1 NEUROOPS_EVAL_REPORT="$(CURDIR)/docs/ai-eval-ollama.md" \
	NEUROOPS_AI_PROVIDER=ollama NEUROOPS_AI_OLLAMA_URL=http://localhost:11434 \
	NEUROOPS_AI_MODEL=$(OLLAMA_MODEL) NEUROOPS_AI_TIMEOUT_SECONDS=300 \
	go test ./pkg/ai -run TestEval -count=1 -v -timeout 40m

.PHONY: reports
reports: ## List the incident reports in S3 and show the last one.
	@bucket=neuroops-reports-$(AWS_ACCOUNT); \
	aws s3 ls "s3://$$bucket/incidents/" --recursive --human-readable | tail -15; \
	last=$$(aws s3 ls "s3://$$bucket/incidents/" --recursive | tail -1 | awk '{print $$4}'); \
	if [ -n "$$last" ]; then echo; echo "$$last"; aws s3 cp "s3://$$bucket/$$last" -; else echo "No report yet"; fi

.PHONY: mttr-manual
mttr-manual: ## Break staging and time how long you take to repair it alone (SCENARIO=bad-tag|bad-probe, default: a surprise).
	@./scripts/mttr.sh manual

.PHONY: mttr-neuroops
mttr-neuroops: ## Break staging and time the repair with the pull request NeuroOps opens.
	@./scripts/mttr.sh neuroops

.PHONY: cli
cli: ## Build kubectl-neuroops into bin/ (then: export PATH=$$PWD/bin:$$PATH; kubectl neuroops incidents -A).
	go build -o bin/kubectl-neuroops ./cmd/kubectl-neuroops

.PHONY: gameday
gameday: ## Inject the 4 failures in a throwaway namespace and measure NeuroOps' time to detect (report in docs/gameday).
	./scripts/gameday.sh

.PHONY: ai-demo
ai-demo: ## Break a readiness probe and show the AI diagnosis and proposed fix (about 2 min).
	@go run ./cmd/kubectl-neuroops demo

.PHONY: demo-video
demo-video: cli ## Record the CLI on the demo cluster: docs/images/demo.gif and bin/neuroops-demo.mp4 (needs vhs, about 5 min).
	@command -v vhs >/dev/null || { echo "Install it first: brew install vhs"; exit 1; }
	@./bin/kubectl-neuroops doctor
	@kubectl delete namespace neuroops-demo --ignore-not-found --timeout=2m >/dev/null
	@PATH="$$PWD/bin:$$PATH" vhs docs/demo.tape; code=$$?; \
		kubectl delete namespace neuroops-demo --ignore-not-found --wait=false >/dev/null; \
		kubectl delete remediationpolicy 00-neuroops-demo --ignore-not-found >/dev/null; \
		[ $$code -eq 0 ] && ls -lh docs/images/demo.gif bin/neuroops-demo.mp4

.PHONY: karpenter-demo
karpenter-demo: ## Ask for more CPU than the nodes have, and time Karpenter adding then removing a Spot node (about 5 min).
	@./scripts/karpenter-demo.sh

.PHONY: promote
promote: ## Promote what staging runs to prod (asks for approval in GitHub, then opens the PR). TAG=<sha> to pick one.
	gh workflow run promote.yml -f tag="$(TAG)"
	@echo "Approve it: https://github.com/SamyBaouche/neuroops/actions/workflows/promote.yml"

.PHONY: rollout
rollout: ## Watch the prod canary (kubectl argo rollouts plugin if installed).
	@if kubectl argo rollouts version >/dev/null 2>&1; then \
		kubectl argo rollouts get rollout neuroops-api -n neuroops --watch; \
	else \
		kubectl get rollout,analysisrun -n neuroops -w; \
	fi

.PHONY: gitops-status
gitops-status: ## Show every Argo CD application with its sync and health status.
	kubectl get applications -n argocd -o 'custom-columns=APP:.metadata.name,WAVE:.metadata.annotations.argocd\.argoproj\.io/sync-wave,SYNC:.status.sync.status,HEALTH:.status.health.status'

.PHONY: argocd
argocd: ## Open the Argo CD UI on http://localhost:8081 and print the admin password.
	@echo "user: admin   password: $$(kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d)"
	kubectl -n argocd port-forward svc/argocd-server 8081:80

.PHONY: grafana
grafana: ## Open Grafana on http://localhost:3000 (admin password printed).
	@echo "user: admin   password: $$(kubectl -n monitoring get secret neuroops-monitoring-grafana -o jsonpath='{.data.admin-password}' | base64 -d)"
	kubectl -n monitoring port-forward svc/neuroops-monitoring-grafana 3000:80

.PHONY: secrets
secrets: ## Store the Slack webhook and GitHub token in AWS Secrets Manager (typed, never in shell history).
	@for id in neuroops/slack-webhook neuroops/github-token; do \
		printf "%s (empty to skip): " "$$id"; read -rs value; echo; \
		if [ -n "$$value" ]; then \
			aws secretsmanager put-secret-value --secret-id "$$id" --secret-string "$$value" --no-cli-pager >/dev/null && echo "  stored $$id"; \
		fi; \
	done

.PHONY: access
access: ## Let your current IP reach the cluster API (after a change of network).
	@ip="$$(curl -sf https://checkip.amazonaws.com)/32"; \
	allowed="$$(aws eks describe-cluster --name $(DEMO_CLUSTER) --region $(AWS_REGION) --no-cli-pager \
		--query 'cluster.resourcesVpcConfig.publicAccessCidrs[0]' --output text 2>/dev/null)"; \
	if [ -z "$$allowed" ]; then echo "No cluster, or no AWS session (aws login)"; \
	elif [ "$$ip" = "/32" ]; then echo "Could not find your IP address"; exit 1; \
	elif [ "$$ip" = "$$allowed" ]; then echo "$$ip already allowed"; \
	else echo "API access: $$allowed -> $$ip (2 to 5 min)"; \
		aws eks update-cluster-config --name $(DEMO_CLUSTER) --region $(AWS_REGION) --no-cli-pager \
			--resources-vpc-config "publicAccessCidrs=$$ip" >/dev/null && sleep 20 && \
		aws eks wait cluster-active --name $(DEMO_CLUSTER) --region $(AWS_REGION); fi

.PHONY: panic
panic: ## Kill switch now: delete the demo cluster from AWS, even without Terraform.
	aws lambda invoke --function-name neuroops-killswitch --invocation-type Event /dev/null
	@echo "Kill switch started: the demo cluster is being deleted (about 10 min)."

.PHONY: tf-fmt
tf-fmt: ## Format and validate all Terraform code (no AWS access needed).
	$(TF) fmt -recursive terraform
	@for d in terraform/bootstrap terraform/envs/global terraform/envs/demo; do \
		$(TF) -chdir=$$d init -backend=false -input=false >/dev/null && $(TF) -chdir=$$d validate || exit 1; \
	done

##@ Build

.PHONY: build
build: manifests generate fmt vet ## Build manager binary.
	go build -o bin/manager cmd/main.go

.PHONY: run
run: manifests generate fmt vet ## Run a controller from your host.
	go run ./cmd/main.go

# If you wish to build the manager image targeting other platforms you can use the --platform flag.
# (i.e. docker build --platform linux/arm64). However, you must enable docker buildKit for it.
# More info: https://docs.docker.com/develop/develop-images/build_enhancements/
# Override BASE_IMAGE to build from another registry, e.g.
# make docker-build IMG=<img> BASE_IMAGE=docker.io/library/golang:1.26
.PHONY: docker-build
docker-build: ## Build docker image with the manager.
	$(CONTAINER_TOOL) build $(if $(BASE_IMAGE),--build-arg BASE_IMAGE=$(BASE_IMAGE)) -t ${IMG} .

.PHONY: docker-push
docker-push: ## Push docker image with the manager.
	$(CONTAINER_TOOL) push ${IMG}

# PLATFORMS defines the target platforms for the manager image be built to provide support to multiple
# architectures. (i.e. make docker-buildx IMG=myregistry/mypoperator:0.0.1). To use this option you need to:
# - be able to use docker buildx. More info: https://docs.docker.com/build/buildx/
# - have enabled BuildKit. More info: https://docs.docker.com/develop/develop-images/build_enhancements/
# - be able to push the image to your registry (i.e. if you do not set a valid value via IMG=<myregistry/image:<tag>> then the export will fail)
# To adequately provide solutions that are compatible with multiple platforms, you should consider using this option.
PLATFORMS ?= linux/arm64,linux/amd64,linux/s390x,linux/ppc64le
.PHONY: docker-buildx
docker-buildx: ## Build and push docker image for the manager for cross-platform support
	# copy existing Dockerfile and insert --platform=${BUILDPLATFORM} into Dockerfile.cross, and preserve the original Dockerfile
	sed -e '1 s/\(^FROM\)/FROM --platform=\$$\{BUILDPLATFORM\}/; t' -e ' 1,// s//FROM --platform=\$$\{BUILDPLATFORM\}/' Dockerfile > Dockerfile.cross
	- $(CONTAINER_TOOL) buildx create --name neuroops-builder
	$(CONTAINER_TOOL) buildx use neuroops-builder
	- $(CONTAINER_TOOL) buildx build --push --platform=$(PLATFORMS) $(if $(BASE_IMAGE),--build-arg BASE_IMAGE=$(BASE_IMAGE)) --tag ${IMG} -f Dockerfile.cross .
	- $(CONTAINER_TOOL) buildx rm neuroops-builder
	rm Dockerfile.cross

.PHONY: build-installer
build-installer: manifests generate kustomize ## Generate a consolidated YAML with CRDs and deployment.
	mkdir -p dist
	cd config/manager && "$(KUSTOMIZE)" edit set image controller=${IMG}
	"$(KUSTOMIZE)" build config/default > dist/install.yaml

##@ Deployment

ifndef ignore-not-found
  ignore-not-found = false
endif

.PHONY: install
install: manifests kustomize ## Install CRDs into the K8s cluster specified in ~/.kube/config.
	@out="$$( "$(KUSTOMIZE)" build config/crd 2>/dev/null || true )"; \
	if [ -n "$$out" ]; then echo "$$out" | "$(KUBECTL)" apply -f -; else echo "No CRDs to install; skipping."; fi

.PHONY: uninstall
uninstall: manifests kustomize ## Uninstall CRDs from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	@out="$$( "$(KUSTOMIZE)" build config/crd 2>/dev/null || true )"; \
	if [ -n "$$out" ]; then echo "$$out" | "$(KUBECTL)" delete --ignore-not-found=$(ignore-not-found) -f -; else echo "No CRDs to delete; skipping."; fi

.PHONY: deploy
deploy: manifests kustomize ## Deploy controller to the K8s cluster specified in ~/.kube/config.
	cd config/manager && "$(KUSTOMIZE)" edit set image controller=${IMG}
	"$(KUSTOMIZE)" build config/default | "$(KUBECTL)" apply -f -

.PHONY: undeploy
undeploy: kustomize ## Undeploy controller from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	"$(KUSTOMIZE)" build config/default | "$(KUBECTL)" delete --ignore-not-found=$(ignore-not-found) -f -

##@ Dependencies

## Location to install dependencies to
LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p "$(LOCALBIN)"

## Tool Binaries
KUBECTL ?= kubectl
KIND ?= kind
KUSTOMIZE ?= $(LOCALBIN)/kustomize
CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen
ENVTEST ?= $(LOCALBIN)/setup-envtest
GOLANGCI_LINT = $(LOCALBIN)/golangci-lint

## Tool Versions
KUSTOMIZE_VERSION ?= v5.8.1
CONTROLLER_TOOLS_VERSION ?= v0.22.0

#ENVTEST_VERSION is the controller-runtime version to use for setup-envtest, derived from go.mod
ENVTEST_VERSION ?= $(shell v='$(call gomodver,sigs.k8s.io/controller-runtime)'; \
  [ -n "$$v" ] || { echo "Set ENVTEST_VERSION manually (controller-runtime replace has no tag)" >&2; exit 1; }; \
  printf '%s\n' "$$v")

#ENVTEST_K8S_VERSION is the version of Kubernetes to use for setting up ENVTEST binaries (i.e. 1.31)
ENVTEST_K8S_VERSION ?= $(shell v='$(call gomodver,k8s.io/api)'; \
  [ -n "$$v" ] || { echo "Set ENVTEST_K8S_VERSION manually (k8s.io/api replace has no tag)" >&2; exit 1; }; \
  printf '%s\n' "$$v" | sed -E 's/^v?[0-9]+\.([0-9]+).*/1.\1/')

GOLANGCI_LINT_VERSION ?= v2.13.1
.PHONY: kustomize
kustomize: $(KUSTOMIZE) ## Download kustomize locally if necessary.
$(KUSTOMIZE): $(LOCALBIN)
	$(call go-install-tool,$(KUSTOMIZE),sigs.k8s.io/kustomize/kustomize/v5,$(KUSTOMIZE_VERSION))

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Download controller-gen locally if necessary.
$(CONTROLLER_GEN): $(LOCALBIN)
	$(call go-install-tool,$(CONTROLLER_GEN),sigs.k8s.io/controller-tools/cmd/controller-gen,$(CONTROLLER_TOOLS_VERSION))

.PHONY: setup-envtest
setup-envtest: envtest ## Download the binaries required for ENVTEST in the local bin directory.
	@echo "Setting up envtest binaries for Kubernetes version $(ENVTEST_K8S_VERSION)..."
	@"$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path || { \
		echo "Error: Failed to set up envtest binaries for version $(ENVTEST_K8S_VERSION)."; \
		exit 1; \
	}

.PHONY: envtest
envtest: $(ENVTEST) ## Download setup-envtest locally if necessary.
$(ENVTEST): $(LOCALBIN)
	$(call go-install-tool,$(ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))

.PHONY: golangci-lint
golangci-lint: $(GOLANGCI_LINT) ## Download golangci-lint locally if necessary.
$(GOLANGCI_LINT): $(LOCALBIN)
	$(call go-install-tool,$(GOLANGCI_LINT),github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION))
	@test -f .custom-gcl.yml && { \
		echo "Building custom golangci-lint with plugins..." && \
		$(GOLANGCI_LINT) custom --destination $(LOCALBIN) --name golangci-lint-custom && \
		mv -f $(LOCALBIN)/golangci-lint-custom $(GOLANGCI_LINT); \
	} || true

# go-install-tool will 'go install' any package with custom target and name of binary, if it doesn't exist
# $1 - target path with name of binary
# $2 - package url which can be installed
# $3 - specific version of package
define go-install-tool
@[ -f "$(1)-$(3)" ] && [ "$$(readlink -- "$(1)" 2>/dev/null)" = "$(1)-$(3)" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f "$(1)" ;\
GOBIN="$(LOCALBIN)" go install $${package} ;\
mv "$(LOCALBIN)/$$(basename "$(1)")" "$(1)-$(3)" ;\
} ;\
ln -sf "$$(realpath "$(1)-$(3)")" "$(1)"
endef

define gomodver
$(shell go list -m -f '{{if .Replace}}{{.Replace.Version}}{{else}}{{.Version}}{{end}}' $(1) 2>/dev/null)
endef

##@ Local dev

KIND_DEV_CLUSTER ?= neuroops-dev

.PHONY: kind-up
kind-up: manifests ## Create the local kind cluster and install the CRDs.
	@kind get clusters | grep -qx $(KIND_DEV_CLUSTER) || kind create cluster --name $(KIND_DEV_CLUSTER)
	$(MAKE) install

.PHONY: kind-down
kind-down: ## Delete the local kind cluster.
	kind delete cluster --name $(KIND_DEV_CLUSTER)
