"""Draws docs/architecture/aws-architecture.svg and .png.

    pip install diagrams cairosvg pillow && python docs/architecture/diagram.py

Icons come from the `diagrams` package (AWS Architecture Icons and project logos).
"""
import base64, io, pathlib, site, sys
from html import escape
import cairosvg
from PIL import Image

ROOTS = [pathlib.Path(p) / "resources" for p in site.getsitepackages() + sys.path if p]
RES = next(p for p in ROOTS if (p / "aws").exists())
OUT = pathlib.Path(__file__).parent
W, H = 1860, 1060
INK, MUTE = "#1b2733", "#5b6b7b"
o = []


def icon(path, x, y, s=48):
    im = Image.open(RES / path).convert("RGBA")
    im.thumbnail((144, 144))
    b = io.BytesIO(); im.save(b, "PNG")
    o.append(f'<image x="{x}" y="{y}" width="{s}" height="{s}" '
             f'href="data:image/png;base64,{base64.b64encode(b.getvalue()).decode()}"/>')


def text(x, y, s, size=15, w=400, c=INK, a="start"):
    o.append(f'<text x="{x}" y="{y}" font-size="{size}" font-weight="{w}" fill="{c}" text-anchor="{a}">{escape(s)}</text>')


def box(x, y, w, h, stroke="#c9d3dc", fill="#fff", sw=1.5, dash="", r=8):
    d = f' stroke-dasharray="{dash}"' if dash else ""
    o.append(f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="{r}" fill="{fill}" stroke="{stroke}" stroke-width="{sw}"{d}/>')


def tile(x, y, w, h, ic, title, lines, stroke="#c9d3dc", fill="#fff", sw=1.5):
    box(x, y, w, h, stroke, fill, sw)
    for i, p in enumerate(ic if isinstance(ic, list) else [ic]):
        icon(p, x + 12 + i * 44, y + 12, 38)
    text(x + 12, y + 72, title, 16, 700)
    for i, l in enumerate(lines):
        text(x + 12, y + 91 + i * 17, l, 13, 400, MUTE)


def arrow(pts, c=INK, dash="", n=None, at=None):
    d = f' stroke-dasharray="{dash}"' if dash else ""
    p = " ".join(f"{x},{y}" for x, y in pts)
    o.append(f'<polyline points="{p}" fill="none" stroke="{c}" stroke-width="2.2"{d} marker-end="url(#a{c[1:]})"/>')
    if n:
        x, y = at
        o.append(f'<circle cx="{x}" cy="{y}" r="13" fill="{c}"/>')
        text(x, y + 5, str(n), 14, 700, "#fff", "middle")


ORANGE, GREEN, RED, PURPLE, BLUE = "#c2570c", "#15803d", "#b91c1c", "#6d28d9", "#1d4ed8"

# Frames
box(330, 40, 1320, 850, "#232f3e", "#fbfcfd", 2)
o.append('<rect x="330" y="40" width="250" height="34" fill="#232f3e"/>')
text(345, 63, "AWS Cloud · us-east-1", 16, 700, "#fff")
box(600, 130, 720, 740, "#7c3aed", "#fdfcff", 2)
text(618, 158, "VPC 10.42.0.0/16", 16, 700, "#6d28d9")
icon("aws/network/internet-gateway.png", 780, 138, 28)
text(814, 158, "Internet gateway · no NAT, no load balancer", 13, 400, MUTE)
box(625, 180, 670, 670, "#ed7100", "#fffdfa", 2)
icon("aws/compute/elastic-kubernetes-service.png", 640, 192, 44)
text(694, 212, "Amazon EKS 1.37", 17, 700, "#b45309")
text(694, 232, "API open to one IP · access entries · created and destroyed per session", 13, 400, MUTE)

# Left: outside AWS
box(30, 90, 260, 450, "#24292f", "#fff", 2)
icon("onprem/vcs/github.png", 46, 104, 44)
text(100, 133, "GitHub", 18, 700)
for y, t, ls in [(165, "Git repository", ["Source of truth:", "code, Terraform, manifests"]),
                 (290, "GitHub Actions", ["Test, build arm64 + amd64,", "Trivy scan, cosign signature,", "terraform plan on PRs"]),
                 (415, "GHCR releases", ["Operator image, Helm chart,", "kubectl plugin, SBOM"])]:
    box(46, y, 228, 105, "#d5dbe1", "#f7f9fb")
    text(60, y + 28, t, 16, 700)
    for i, l in enumerate(ls):
        text(60, y + 50 + i * 18, l, 13, 400, MUTE)
box(30, 690, 260, 110, "#24292f", "#fff", 2)
icon("onprem/iac/terraform.png", 46, 704, 38)
text(96, 729, "Developer laptop", 16, 700)
text(46, 763, "make up / make down", 14, 400, MUTE)
text(46, 783, "Terraform creates everything", 13, 400, MUTE)

# Regional services
S, WD = "#c9d3dc", 210
tile(360, 190, WD, 130, "aws/security/identity-and-access-management-iam.png", "IAM", ["GitHub OIDC, Pod Identity", "No access keys anywhere"])
tile(360, 360, WD, 130, "aws/security/secrets-manager.png", "Secrets Manager", ["GitHub token,", "Slack webhook"])
tile(360, 525, WD, 130, "aws/compute/ec2-container-registry.png", "ECR", ["Demo app images,", "scanned and signed"])
tile(360, 690, WD, 130, "aws/storage/simple-storage-service-s3.png", "S3", ["Terraform state,", "locked and encrypted"])

# Inside the cluster
tile(645, 260, 200, 140, "onprem/gitops/argocd.png", "Argo CD", ["App of Apps, sync waves,", "self-heal from Git"])
tile(860, 260, 200, 140, ["onprem/monitoring/prometheus.png", "onprem/monitoring/grafana.png"], "Monitoring", ["Prometheus, Grafana, Loki,", "Tempo · SLO burn rate"])
box(1075, 260, 200, 140, PURPLE, "#f5f0ff", 3)
text(1089, 292, "NeuroOps", 19, 700, PURPLE)
text(1089, 313, "operator", 15, 700, PURPLE)
for i, l in enumerate(["Detects the failure,", "plans within guardrails,", "opens a pull request"]):
    text(1089, 341 + i * 18, l, 13, 400, INK)
tile(645, 440, 200, 140, [], "", [])
text(659, 472, "External Secrets", 16, 700); text(659, 492, "Secrets from AWS", 13, 400, MUTE)
text(659, 530, "Kyverno", 16, 700); text(659, 550, "Only signed images run", 13, 400, MUTE)
box(860, 440, 200, 140); text(874, 472, "Staging", 16, 700)
for i, l in enumerate(["Demo app, deployed on", "every merge.", "Watched by NeuroOps"]): text(874, 496 + i * 18, l, 13, 400, MUTE)
box(1075, 440, 200, 140); text(1089, 472, "Production", 16, 700)
for i, l in enumerate(["Demo app, canary", "20 / 50 / 100 %, automatic", "rollback on errors"]): text(1089, 496 + i * 18, l, 13, 400, MUTE)
for x, az, cidr in [(645, "us-east-1a", "10.42.0.0/20"), (965, "us-east-1b", "10.42.16.0/20")]:
    box(x, 625, 310, 200, "#3b82f6", "#f6faff", 1.5, "6 4")
    text(x + 14, 649, f"{az} · public subnet {cidr}", 13, 700, "#1d4ed8")
    icon("aws/compute/ec2.png", x + 14, 672, 48)
    text(x + 74, 692, "t4g.large Spot", 16, 700)
    text(x + 74, 712, "Graviton (arm64), AL2023", 13, 400, MUTE)
    text(x + 14, 754, "No inbound rules from the internet", 13, 400, MUTE)
    text(x + 14, 774, "Prefix delegation: 110 pods per node", 13, 400, MUTE)
    text(x + 14, 794, "S3 traffic through a gateway endpoint", 13, 400, MUTE)

# Right side
tile(1370, 235, 250, 130, "aws/ml/bedrock.png", "Amazon Bedrock", ["Nova 2 Lite: root cause,", "steps and proposed fix"], PURPLE, "#faf7ff", 2)
box(1355, 450, 280, 420, RED, "#fffafa", 2, "7 5")
text(1370, 475, "Cost kill switch", 16, 700, RED)
tile(1370, 490, 118, 118, "aws/cost/budgets.png", "Budgets", ["at 35 USD"])
tile(1502, 490, 118, 118, "aws/integration/eventbridge-scheduler.png", "Scheduler", ["every 3:00 AM"])
tile(1370, 720, 250, 130, "aws/compute/lambda.png", "Lambda", ["Deletes every cluster", "tagged ephemeral"])
tile(1370, 632, 118, 64, [], "", []); icon("aws/integration/simple-notification-service-sns.png", 1380, 645, 38); text(1428, 669, "SNS", 16, 700)
box(1690, 330, 145, 130, "#24292f", "#fff", 2)
icon("saas/chat/slack.png", 1706, 344, 38); text(1706, 404, "Slack", 16, 700); text(1706, 424, "Alerts and advice", 13, 400, MUTE)

# Flows
arrow([(274, 330), (320, 330), (320, 255), (358, 255)], ORANGE, "", 1, (320, 292))
arrow([(274, 375), (305, 375), (305, 590), (358, 590)], ORANGE, "", 2, (305, 480))
arrow([(274, 215), (300, 215), (300, 172), (590, 172), (590, 340), (643, 340)], BLUE, "", 3, (430, 172))
arrow([(570, 425), (608, 425), (608, 475), (643, 475)], BLUE, "", 4, (589, 425))
arrow([(570, 590), (590, 590), (590, 725), (643, 725)], BLUE, "", 5, (590, 660))
arrow([(1130, 400), (1130, 420), (960, 420), (960, 438)], PURPLE, "", 6, (1045, 420))
arrow([(1275, 300), (1368, 300)], PURPLE, "", 7, (1336, 300))
arrow([(1175, 260), (1175, 108), (292, 108)], GREEN, "", 8, (900, 108))
arrow([(1275, 385), (1688, 385)], GREEN, "", 9, (1480, 385))
arrow([(1429, 608), (1429, 630)], RED); arrow([(1429, 696), (1429, 718)], RED); arrow([(1561, 608), (1561, 718)], RED)
arrow([(1370, 785), (1298, 785)], RED, "", 10, (1335, 785))
arrow([(290, 755), (358, 755)], MUTE)

# Legend
L = [(1, ORANGE, "OIDC: a 1-hour role, no AWS key in GitHub"), (2, ORANGE, "Push the signed image to ECR"),
     (3, BLUE, "Argo CD pulls the desired state from Git"), (4, BLUE, "Secrets synced through Pod Identity"),
     (5, BLUE, "Nodes pull images with their IAM role"), (6, PURPLE, "NeuroOps watches staging for failures"),
     (7, PURPLE, "Redacted context out, diagnosis back"), (8, GREEN, "The fix is a pull request: a human merges"),
     (9, GREEN, "Alert with cause and steps"), (10, RED, "Budget or 3 AM: the cluster is deleted")]
for i, (n, c, t) in enumerate(L):
    x, y = 345 + (i % 4) * 335, 925 + (i // 4) * 42
    o.append(f'<circle cx="{x}" cy="{y}" r="13" fill="{c}"/>')
    text(x, y + 5, str(n), 14, 700, "#fff", "middle"); text(x + 22, y + 5, t, 14)
text(30, 925, "How to read it", 16, 700)
text(30, 948, "Follow the numbers. About 0.16 USD", 13, 400, MUTE)
text(30, 966, "per hour while the cluster runs,", 13, 400, MUTE)
text(30, 984, "about 1 USD per month when it is off.", 13, 400, MUTE)
text(30, 58, "NeuroOps on AWS", 24, 700)

marks = "".join(f'<marker id="a{c[1:]}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">'
                f'<path d="M0 0L10 5L0 10z" fill="{c}"/></marker>' for c in [ORANGE, GREEN, RED, PURPLE, BLUE, INK, MUTE])
svg = (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" '
       f'font-family="Inter, Helvetica, Arial, sans-serif"><title>NeuroOps on AWS</title><defs>{marks}</defs>'
       f'<rect width="{W}" height="{H}" fill="#fff"/>{"".join(o)}</svg>')
(OUT / "aws-architecture.svg").write_text(svg)
cairosvg.svg2png(bytestring=svg.encode(), write_to=str(OUT / "aws-architecture.png"), scale=1.5)
