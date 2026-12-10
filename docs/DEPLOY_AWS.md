# Deploying Shared Notes on AWS: console guide

This guide sets up the production environment with the AWS web console only.
You don't need the AWS CLI on your machine. Once it's done, every push to
`main` builds a new image and deploys it automatically through GitHub
Actions.

**What you'll create:**

```
Internet ──HTTPS──▶ Application Load Balancer ──▶ ECS Fargate (1 task, the app) ──▶ RDS PostgreSQL
                                                     ▲ image from ECR, DB password from Secrets Manager
GitHub Actions ──(OIDC role)──▶ ECR push + ECS redeploy
```

**Time:** about 60–90 minutes, mostly waiting for RDS and the certificate.
**Cost:** roughly **$65–80/month** in us-east-1 (§ Costs).

> **Conventions.**
> * Use **one region** for everything, for example `us-east-1` or
>   `ap-south-1`. Check the region selector at the top right of the console
>   before every part.
> * Replace `<REGION>`, `<ACCOUNT_ID>` (top-right menu → your account ID)
>   and the other `<…>` values with your own.
> * Keep a scratch note open: you'll copy several values (marked 📋)
>   between steps.
> * Console layouts change from time to time. If a label differs slightly,
>   look for the equivalent option.

---

## Part 1: Container registry (ECR)

1. Open **Elastic Container Registry** → **Private registry → Repositories**
   → **Create repository**.
2. **Repository name:** `shared-notes`. Leave image tag mutability as
   **Mutable** (the deploy pushes `latest`) and encryption as AES-256.
3. Click **Create**. 📋 Copy the **URI**
   (`<ACCOUNT_ID>.dkr.ecr.<REGION>.amazonaws.com/shared-notes`).

## Part 2: Let GitHub Actions deploy without stored keys (OIDC)

### 2a. Identity provider (once per AWS account)

1. **IAM** → **Identity providers** → **Add provider**.
2. Fill in:
   * Provider type: **OpenID Connect**.
   * Provider URL: `https://token.actions.githubusercontent.com`
   * Audience: `sts.amazonaws.com`
3. Click **Add provider**. If one already exists for this URL, skip this
   step.

### 2b. Deploy role

1. Go to **IAM** → **Roles** → **Create role**.
2. Fill in:
   * Trusted entity type: **Web identity**.
   * Identity provider: `token.actions.githubusercontent.com`.
   * Audience: `sts.amazonaws.com`.
   * GitHub organization: `atulcodes`.
   * GitHub repository: `Shared_Notes_App`.
   * GitHub branch: `main`.
3. Click **Next**. Don't attach any policies yet. Click **Next**.
4. **Role name:** `shared-notes-github-deploy` → **Create role**.
5. Open the role → **Permissions** → **Add permissions → Create inline
   policy** → **JSON**, and paste this (replace the placeholders):

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       { "Effect": "Allow", "Action": "ecr:GetAuthorizationToken", "Resource": "*" },
       {
         "Effect": "Allow",
         "Action": [
           "ecr:BatchCheckLayerAvailability", "ecr:BatchGetImage", "ecr:CompleteLayerUpload",
           "ecr:InitiateLayerUpload", "ecr:PutImage", "ecr:UploadLayerPart"
         ],
         "Resource": "arn:aws:ecr:<REGION>:<ACCOUNT_ID>:repository/shared-notes"
       },
       {
         "Effect": "Allow",
         "Action": ["ecs:UpdateService", "ecs:DescribeServices"],
         "Resource": "arn:aws:ecs:<REGION>:<ACCOUNT_ID>:service/notes-cluster/notes-service"
       }
     ]
   }
   ```
6. **Policy name:** `deploy` → **Create policy**.
7. 📋 Copy the role **ARN** (`arn:aws:iam::<ACCOUNT_ID>:role/shared-notes-github-deploy`).

### 2c. Tell GitHub about it, then push the first image

1. On GitHub, open the repo → **Settings** → **Secrets and variables** →
   **Actions** → **Variables** tab → **New repository variable**.
2. Add these three:

   | Name | Value |
   |---|---|
   | `AWS_REGION` | `<REGION>` |
   | `AWS_ROLE_ARN` | the role ARN from 2b |
   | `ECR_REPOSITORY` | `shared-notes` |

3. Go to the **Actions** tab → **deploy** workflow → **Run workflow** →
   `main`.
4. Wait for it to go green. In ECR you should now see the image tagged
   `latest`. (The ECS step is skipped until Part 10.)

## Part 3: Security groups (firewall rules)

Go to **VPC** → **Security groups** → **Create security group**. Use the
**default VPC** for all three.

| Name | Inbound rules (Type / Port / Source) |
|---|---|
| `notes-alb-sg` | HTTP / 80 / `0.0.0.0/0` and `::/0`; HTTPS / 443 / `0.0.0.0/0` and `::/0` |
| `notes-app-sg` | Custom TCP / 8080 / *security group* `notes-alb-sg` |
| `notes-db-sg` | PostgreSQL / 5432 / *security group* `notes-app-sg` |

Leave the outbound rules at their default (all traffic). Create them **in
this order**, because each rule refers to the group before it.

## Part 4: Database (RDS PostgreSQL)

1. **RDS** → **Databases** → **Create database** → **Standard create**.
2. Engine and template:
   * **Engine:** PostgreSQL, version **17.x** (latest minor).
   * **Templates:** *Production* if you want Multi-AZ high availability
     (about 2× the DB cost). Otherwise choose *Dev/Test*. Single-AZ is fine
     to start.
3. Settings:
   * **DB instance identifier:** `notes-db`
   * **Master username:** `notes_admin`
   * **Credentials management:** **Managed in AWS Secrets Manager**. AWS
     generates and stores the password, so you never see or copy it.
4. Instance and storage:
   * **Instance class:** Burstable → **db.t4g.micro**. That's enough for
     1K DAU; pick `db.t4g.small` for extra headroom.
   * **Storage:** gp3, **20 GiB**, with **storage autoscaling** on.
5. Connectivity:
   * Compute resource: **Don't connect to an EC2 compute resource**.
   * VPC: **default**.
   * **Public access: No**.
   * VPC security group: **Choose existing** → select `notes-db-sg` and
     **remove `default`**.
6. **Additional configuration** (expand it):
   * **Initial database name:** `notes`. Don't skip this.
   * Backups: keep 7 days.
   * Enable **deletion protection**.
7. Click **Create database**. It takes about 10 minutes. You can continue
   with Parts 5–8 meanwhile.
8. When the status is *Available*, open `notes-db` and copy two values:
   * 📋 **Endpoint**, from *Connectivity & security*
     (`notes-db.xxxx.<REGION>.rds.amazonaws.com`).
   * 📋 **Secret ARN**, from *Configuration* → *Master credentials ARN*
     (`arn:aws:secretsmanager:<REGION>:<ACCOUNT_ID>:secret:rds!db-…`).

## Part 5: Task execution role (lets ECS pull the image and read the DB secret)

1. **IAM** → **Roles**. If `ecsTaskExecutionRole` already exists, open it
   and go to step 3.
2. Otherwise create it:
   * Click **Create role** → **AWS service** → service **Elastic Container
     Service** → use case **Elastic Container Service Task** → **Next**.
   * Attach the managed policy `AmazonECSTaskExecutionRolePolicy` →
     **Next**.
   * Name it `ecsTaskExecutionRole` → **Create role**.
3. Open the role → **Add permissions → Create inline policy → JSON**:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       { "Effect": "Allow", "Action": "secretsmanager:GetSecretValue", "Resource": "<SECRET_ARN_FROM_PART_4>" }
     ]
   }
   ```
4. Name it `read-notes-db-secret` → **Create policy**.
5. 📋 Copy the role ARN (`arn:aws:iam::<ACCOUNT_ID>:role/ecsTaskExecutionRole`).

## Part 6: Log group

**CloudWatch** → **Log groups** → **Create log group**:
* Name: `/ecs/shared-notes`
* Retention: **30 days**

## Part 7: HTTPS certificate (skip if you have no domain yet)

1. **Certificate Manager (ACM)** in the **same region** → **Request** →
   **Request a public certificate**.
2. **Domain name:** for example `notes.yourdomain.com`. Choose **DNS
   validation** → **Request**.
3. Open the certificate and add the shown **CNAME** record at your DNS
   provider. If the domain is in Route 53, click **Create records in
   Route 53**.
4. Wait until the status is **Issued**, usually 5–30 minutes.

> No domain? You can run on the load balancer's `http://…elb.amazonaws.com`
> address for testing. In that case:
> * Skip the HTTPS listener in Part 8.
> * Set `SECURE_COOKIES` to `false` in Part 9.
>
> Passwords travel unencrypted without HTTPS, so do this for testing only.

## Part 8: Load balancer

### 8a. Target group

1. **EC2** → **Target groups** → **Create target group**.
2. Basic settings:
   * **Target type:** **IP addresses** (required for Fargate).
   * **Name:** `notes-tg`.
   * **Protocol / port:** HTTP / **8080**.
   * **VPC:** default.
3. Health checks:
   * Path: `/healthz`.
   * Under *Advanced*, set healthy threshold **2** and interval **10 s**.
4. Click **Next**. Don't register any targets (ECS does that) → **Create
   target group**.
5. Open `notes-tg` → **Attributes** → **Edit** → set **Deregistration
   delay** to **30** seconds → **Save**.

### 8b. Application Load Balancer

1. **EC2** → **Load balancers** → **Create load balancer** → **Application
   Load Balancer**.
2. Basic settings:
   * **Name:** `notes-alb`.
   * **Scheme:** Internet-facing.
   * **IP type:** IPv4.
3. **Network mapping:** default VPC; tick **at least two** Availability
   Zones/subnets. 📋 Note which subnets you picked.
4. **Security groups:** select `notes-alb-sg` and remove `default`.
5. **Listeners:**
   * With a certificate: set the listener to **HTTPS : 443** → forward to
     `notes-tg`, and pick your ACM certificate under *Secure listener
     settings*.
   * Without one: **HTTP : 80** → forward to `notes-tg`.
6. Click **Create load balancer**.
7. HTTPS only: open the ALB → **Listeners** → **Add listener** → HTTP : 80 →
   action **Redirect to URL** → HTTPS, port 443, status 301 → **Add**.
8. 📋 Copy the ALB **DNS name**.

WebSockets work through the ALB with no extra settings. The app pings every
25 s, so the default 60 s idle timeout is fine.

## Part 9: ECS cluster and task definition

### 9a. Cluster

**Elastic Container Service** → **Clusters** → **Create cluster**:
* Name: `notes-cluster`
* Infrastructure: **AWS Fargate (serverless)** only

Click **Create**.

### 9b. Task definition

1. Go to **ECS** → **Task definitions** → **Create new task definition** →
   **Create new task definition with JSON**.
2. Replace everything with the JSON below and fill in the `<…>` values:
   * `<ECR_URI>` from Part 1.
   * `<DB_ENDPOINT>` and `<SECRET_ARN>` from Part 4.
   * `<REGION>` and `<ACCOUNT_ID>`.
3. Set `SECURE_COOKIES` to `"false"` **only** if you skipped HTTPS.

```json
{
  "family": "shared-notes",
  "requiresCompatibilities": ["FARGATE"],
  "networkMode": "awsvpc",
  "cpu": "512",
  "memory": "1024",
  "runtimePlatform": { "cpuArchitecture": "X86_64", "operatingSystemFamily": "LINUX" },
  "executionRoleArn": "arn:aws:iam::<ACCOUNT_ID>:role/ecsTaskExecutionRole",
  "containerDefinitions": [
    {
      "name": "app",
      "image": "<ECR_URI>:latest",
      "essential": true,
      "portMappings": [{ "containerPort": 8080, "protocol": "tcp" }],
      "environment": [
        { "name": "DB_HOST", "value": "<DB_ENDPOINT>" },
        { "name": "DB_NAME", "value": "notes" },
        { "name": "DB_SSLMODE", "value": "require" },
        { "name": "TRUST_PROXY", "value": "true" },
        { "name": "SECURE_COOKIES", "value": "true" },
        { "name": "MAX_EDITORS_PER_NOTE", "value": "10" },
        { "name": "ADMIN_EMAILS", "value": "<YOUR_EMAIL>" }
      ],
      "secrets": [
        { "name": "DB_USER", "valueFrom": "<SECRET_ARN>:username::" },
        { "name": "DB_PASSWORD", "valueFrom": "<SECRET_ARN>:password::" }
      ],
      "logConfiguration": {
        "logDriver": "awslogs",
        "options": {
          "awslogs-group": "/ecs/shared-notes",
          "awslogs-region": "<REGION>",
          "awslogs-stream-prefix": "app"
        }
      },
      "stopTimeout": 30
    }
  ]
}
```

4. Click **Create**.

> **Admin account.** Put the email you will register with in
> `ADMIN_EMAILS`. Separate several with commas. That account becomes an
> admin when it registers, or at the next deploy if it already exists. From
> the **Admin** page you can then make other users Admin, Premium or
> Standard, so you don't need to edit the task definition for each one.

> The app creates its tables automatically on first start (embedded
> migrations), so you don't need to run any SQL by hand.

## Part 10: ECS service

1. Open `notes-cluster` → **Services** → **Create**.
2. Compute and deployment configuration:
   * **Compute options:** **Launch type** → **FARGATE**, platform version
     **LATEST**.
   * **Application type:** Service.
   * **Task definition:** family `shared-notes`, latest revision.
   * **Service name:** `notes-service`.
   * **Desired tasks:** **1**.
3. **Deployment options.** These settings are **important**:
   * Deployment type: **Rolling update**.
   * **Min running tasks %: `0`**.
   * **Max running tasks %: `100`**.
   * Turn on the **deployment circuit breaker** with **rollback**.

   > Why: the app deliberately runs as **one instance at a time** (see
   > DESIGN.md §8.2). These settings make ECS stop the old task before
   > starting the new one. With the defaults (100/200), the new task would
   > wait for the old one forever and the deployment would fail. During a
   > deploy, users see "Reconnecting…" for about a minute, and their edits
   > are kept locally and merged afterwards.
4. **Networking:**
   * VPC: **default**.
   * Subnets: the same ones you picked for the ALB.
   * Security group: **use existing** → `notes-app-sg`, and remove
     `default`.
   * **Public IP: turned ON.** The task needs it to pull from ECR in the
     default VPC, which has no NAT gateway. Inbound traffic is still
     restricted to the ALB by `notes-app-sg`.
5. **Load balancing:**
   * Type: **Application Load Balancer** → use the existing `notes-alb`.
   * Container: `app 8080:8080`.
   * Listener: use the existing one (**443**, or **80** without HTTPS).
   * Target group: use the existing `notes-tg`.
   * **Health check grace period:** 60 s.
6. Click **Create**. After 2–4 minutes the service should show **1/1 tasks
   running**, and the target in `notes-tg` should be **healthy**.

### 10b. Turn on automatic deploys

Add two more GitHub repository variables (as in Part 2c):

| Name | Value |
|---|---|
| `ECS_CLUSTER` | `notes-cluster` |
| `ECS_SERVICE` | `notes-service` |

From now on, every push to `main` builds an image, pushes it to ECR, and
redeploys the service.

## Part 11: DNS (if using a domain)

* **Route 53:** open the hosted zone → **Create record**.
  * Name `notes`, type **A**, **Alias** on.
  * Route traffic to **Alias to Application and Classic Load Balancer** →
    your region → `notes-alb`.
* **Other DNS provider:** add a **CNAME** from `notes.yourdomain.com` to
  the ALB DNS name.

## Part 12: Verify

1. Open `https://notes.yourdomain.com/healthz` (or
   `http://<ALB DNS>/healthz`). You should see `{"ok":true,…}`.
2. Open the site and register **two** accounts, using a second browser or a
   private window for the second one.
3. With account A, create a note → **Share** → enter B's email.
4. Open the same note as B and type in both windows. Text should appear in
   the other window within a fraction of a second, with avatars at the top
   right.
5. Check the logs: **CloudWatch** → **Log groups** → `/ecs/shared-notes`.

## Part 13: Recommended extras (optional)

* **Alarms** (CloudWatch → Alarms → Create alarm), sent to an SNS email
  topic:
  * ALB `HTTPCode_Target_5XX_Count` > 10 over 5 minutes.
  * Target group `UnHealthyHostCount` ≥ 1 for 3 minutes.
  * RDS `CPUUtilization` > 80% for 15 minutes.
  * RDS `FreeStorageSpace` < 2 GB.
* **AWS WAF** on the ALB with the *Core rule set* and a rate-based rule,
  for extra brute-force protection.
* **Budgets:** Billing → Budgets → create a monthly cost budget with an
  email alert.

## Costs (approximate, us-east-1, on-demand)

| Item | ≈ $/month |
|---|---|
| Fargate, 0.5 vCPU / 1 GB, 24×7 | 18 |
| Application Load Balancer (base plus light LCU usage) | 18–22 |
| RDS db.t4g.micro Single-AZ + 20 GB gp3 | 15 |
| Public IPv4 addresses (ALB ×2, task ×1) | 11 |
| Secrets Manager, ECR, CloudWatch Logs | 2–3 |
| **Total** | **≈ 65–80** |

Multi-AZ RDS adds about $13. Check the AWS Pricing Calculator for your
region.

## Troubleshooting

| Symptom | Likely cause and fix |
|---|---|
| Task stops right after starting, and the logs mention `database unreachable` | `notes-db-sg` doesn't allow 5432 from `notes-app-sg`, or `DB_HOST` is wrong |
| Task can't start: `CannotPullContainerError` | Public IP is off on the service, or the image doesn't exist (run the deploy workflow) |
| `ResourceInitializationError … secrets` | `ecsTaskExecutionRole` is missing the inline policy for the secret ARN |
| Logs repeat `another instance is serving; waiting…` | The deployment settings aren't min 0% / max 100% (Part 10 step 3). Fix them and redeploy |
| ALB returns 502/503 | The target isn't healthy yet. Check the target group health and the task logs |
| You sign in, then appear signed out immediately | `SECURE_COOKIES=true` while you're browsing over plain HTTP |
| No **Admin** link in the sidebar | Your email isn't in `ADMIN_EMAILS` (it's case-insensitive and must match exactly), or the service hasn't been redeployed since you added it |
| Live editing shows "Reconnecting…" forever | A proxy or firewall between you and the ALB is blocking WebSockets. Check the browser devtools Network → WS tab |
| GitHub deploy fails with `Not authorized to perform sts:AssumeRoleWithWebIdentity` | The role's trust policy repo/branch doesn't match `atulcodes/Shared_Notes_App` on `main` |

## Tearing it down

Delete in this order:
1. ECS service, then the cluster.
2. ALB, then the target group.
3. RDS. Disable deletion protection first, and take a final snapshot if
   you want one.
4. ECR repository, the log group, the security groups and the IAM roles.
