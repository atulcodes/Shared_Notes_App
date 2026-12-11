# Deploying Shared Notes on AWS: console guide

This guide sets up the **production** environment with the AWS web console
only, in the **Mumbai region (`ap-south-1`)** so users in India get low
latency. You don't need the AWS CLI on your machine. Once it's done, you
deploy with **one button**: GitHub → **Actions** → **deploy** → **Run
workflow** (Part 10c). Pushes never deploy by themselves.

The other environment is **local development** with docker compose (see
the README); it shares nothing with production.

**What you'll create:**

```
Internet ──HTTPS──▶ Application Load Balancer ──▶ ECS Fargate (1 task, the app) ──▶ RDS PostgreSQL
                                                     ▲ image from ECR, DB password from Secrets Manager
GitHub Actions "Run workflow" ──(OIDC role)──▶ ECR push + new ECS task definition revision
notes.yourdomain.in ──Route 53──▶ the load balancer (HTTPS certificate from ACM)
```

**Time:** about 60–90 minutes of work, mostly waiting for RDS and the
certificate. Amazon SES production access (for activation, email-change
and password-reset email) can take **up to a day** to be approved, so
start Part 4b early. **New accounts can't be used until their activation
email arrives**, so until SES is approved only people whose addresses you
verified in SES can sign up.
**Cost:** roughly **$60–75/month** in Mumbai, plus the domain (§ Costs).
AWS bills by the hour, so a **short trial of 7 days costs about $14–18**,
as long as you delete everything afterwards (§ Tearing it down). Set up
the budget alert in Part 0b first, whatever the length.

> **Conventions.**
> * Use **one region** for everything: **Asia Pacific (Mumbai)
>   `ap-south-1`**. Check the region selector at the top right of the
>   console before every part (Route 53 and IAM are global and show
>   "Global" instead).
> * **Placeholders.** Text in angle brackets, like `<ACCOUNT_ID>`, stands
>   for a value of your own. Replace the whole thing, brackets included:
>   `arn:aws:iam::<ACCOUNT_ID>:role/x` becomes
>   `arn:aws:iam::123456789012:role/x`. Each step that has placeholders
>   lists them, how many times each appears and where its value comes
>   from. Before saving, search the text for `<` (Cmd+F / Ctrl+F): nothing
>   should be left, except where a step says otherwise.
>   * `<ACCOUNT_ID>` is your 12-digit AWS account ID: click your account
>     name at the top right of the console. It is shown with dashes
>     (`1234-5678-9012`); type it **without** them (`123456789012`).
>   * `yourdomain.in` stands for the domain you buy in Part 0, and
>     `notes.yourdomain.in` for the app's address. Replace them wherever
>     they appear in text you paste.
>   * Values you copy from the console (marked 📋) already contain your
>     account ID: AWS fills it in, so there is nothing to replace in them.
> * Keep a scratch note open: you'll copy several values (marked 📋)
>   between steps.
> * **Set up from an earlier version of this guide** (deploy on every
>   push)? Do Part 2b steps 5–6 (trust policy and the new permissions),
>   Part 2c steps 1–4 (the `production` environment), and Part 10b, then
>   delete the old *repository* variables. Moving an existing setup to
>   Mumbai means creating it again there and copying the data (RDS
>   snapshot copy to `ap-south-1`).
> * Console layouts change from time to time. If a label differs slightly,
>   look for the equivalent option.

---

## Part 0: Domain name

People reach the app at an address like `https://notes.yourdomain.in`. You
need a domain whose DNS is hosted in **Route 53**, which makes the
certificate (Part 7), email (Part 4b) and address (Part 11) one click each.
Pick **one** of these:

* **A. Buy it in Route 53** (simplest; `.com` about $14/year, `.in` if
  Route 53 lists it for you).
  1. **Route 53** → **Domains → Registered domains** → **Register
     domains**.
  2. Search for the name, add it to the cart, fill in the contact details
     (turn on **privacy protection**), and pay.
  3. Route 53 creates the **hosted zone** for you. Registration takes from
     minutes to a few hours; you get an email when it's done.
* **B. Buy a `.in` at an Indian registrar** (GoDaddy India, BigRock,
  Hostinger and others; about ₹600–1,000/year), then hand its DNS to
  Route 53:
  1. **Route 53** → **Hosted zones** → **Create hosted zone**. Domain name:
     `yourdomain.in`, type **Public** → **Create**.
  2. Open the zone and 📋 copy the four **NS** values
     (`ns-123.awsdns-…`).
  3. At your registrar, open the domain's **DNS / Nameservers** settings,
     choose **custom nameservers**, and paste the four values (without
     the trailing dots).
  4. Wait for it to take effect, usually under an hour (up to 48 hours).
     Check with `nslookup -type=NS yourdomain.in`.

> The hosted zone costs $0.50/month. Leave the domain's **auto-renew** on:
> if it lapses, the app's address stops working.

## Part 0b: Budget alert (do this first)

Several resources here bill by the hour **even when the app is stopped**
(the load balancer, its public IP addresses, RDS). A budget alert emails
you if anything costs more than expected, for example something left
behind after a teardown.

1. **Billing and Cost Management** → **Budgets** → **Create budget**.
2. Choose **Customize (advanced)** → **Cost budget** → **Next**.
3. Name `notes-monthly`, period **Monthly**, budget amount **$20** for a
   7-day trial. For a longer run use about **$80**.
4. **Configure alerts** → add three thresholds, each emailing you:
   * **50%** of the budgeted amount, **Actual**;
   * **80%**, **Actual**;
   * **100%**, **Forecasted**.
5. **Create budget**.

> Billing data lags by up to a day, so a budget is a **safety net, not a
> timer**. For a trial, also put a reminder in your calendar for the
> teardown day.
>
> Optional, also free: **Billing and Cost Management** → **Cost Anomaly
> Detection** → create a monitor for *AWS services* with an email alert.

> **Short trial (a few days)?** The defaults below already suit it
> (Dev/Test, Single-AZ RDS). Also:
> * set the log group's retention to **7 days** in Part 6;
> * leave deletion protection on in Part 4, and turn it off when tearing
>   down;
> * skip the optional extras in Part 13 (WAF, Multi-AZ).

## Part 1: Container registry (ECR)

1. Open **Elastic Container Registry** → **Private registry → Repositories**
   → **Create repository**.
2. **Repository name:** `shared-notes`. Set image tag mutability to
   **Immutable**: each image is tagged with its git commit, so a tag must
   never change. Leave encryption as AES-256.
3. Click **Create**. 📋 Copy the **URI**. It looks like
   `123456789012.dkr.ecr.ap-south-1.amazonaws.com/shared-notes`, with your
   account ID already in it. This is `<ECR_URI>` in Part 9b.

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
   * GitHub branch: leave empty (step 5 restricts it to the `production`
     environment instead).
3. Click **Next**. Don't attach any policies yet. Click **Next**.
4. **Role name:** `shared-notes-github-deploy` → **Create role**.
5. **Only the production deploy job may use this role.** Open the role →
   **Trust relationships** → **Edit trust policy**, replace **everything**
   with this, and click **Update policy**. Replace `<ACCOUNT_ID>` (1 place)
   with your account ID:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {
         "Effect": "Allow",
         "Principal": {
           "Federated": "arn:aws:iam::<ACCOUNT_ID>:oidc-provider/token.actions.githubusercontent.com"
         },
         "Action": "sts:AssumeRoleWithWebIdentity",
         "Condition": {
           "StringEquals": {
             "token.actions.githubusercontent.com:aud": "sts.amazonaws.com",
             "token.actions.githubusercontent.com:sub": "repo:atulcodes@50452400/Shared_Notes_App@1490370341:environment:production"
           }
         }
       }
     ]
   }
   ```

   The `sub` value is the job's identity, and AWS compares it exactly
   (case included). A job that runs in a GitHub *environment* presents
   that environment, not the branch. This repository's identity includes
   the GitHub account's and repository's numeric IDs (`@50452400`,
   `@1490370341`); they never change, so renaming the repo or account
   can't let someone else take over the role. Repositories without IDs
   present `repo:OWNER/REPO:environment:production`.

   **Not sure which form yours uses?** Every deploy run shows an **OIDC
   identity** notice on its run page, with the exact `sub` it presented.
   Copy that value into the policy.
6. Open the role → **Permissions** → **Add permissions → Create inline
   policy** → **JSON**, and paste this. Replace **`<ACCOUNT_ID>`** with
   your 12-digit account ID, without dashes. It appears **3 times**: in
   the `ecr:…` resource, the `ecs:UpdateService` resource and the
   `iam:PassRole` resource. Nothing else changes. Searching for `<` should
   then find nothing.

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       { "Effect": "Allow", "Action": "ecr:GetAuthorizationToken", "Resource": "*" },
       {
         "Effect": "Allow",
         "Action": [
           "ecr:BatchCheckLayerAvailability", "ecr:BatchGetImage", "ecr:CompleteLayerUpload",
           "ecr:InitiateLayerUpload", "ecr:PutImage", "ecr:UploadLayerPart", "ecr:DescribeImages"
         ],
         "Resource": "arn:aws:ecr:ap-south-1:<ACCOUNT_ID>:repository/shared-notes"
       },
       {
         "Effect": "Allow",
         "Action": ["ecs:UpdateService", "ecs:DescribeServices"],
         "Resource": "arn:aws:ecs:ap-south-1:<ACCOUNT_ID>:service/notes-cluster/notes-service"
       },
       {
         "Effect": "Allow",
         "Action": ["ecs:DescribeTaskDefinition", "ecs:RegisterTaskDefinition"],
         "Resource": "*"
       },
       {
         "Effect": "Allow",
         "Action": "iam:PassRole",
         "Resource": "arn:aws:iam::<ACCOUNT_ID>:role/ecsTaskExecutionRole",
         "Condition": { "StringEquals": { "iam:PassedToService": "ecs-tasks.amazonaws.com" } }
       }
     ]
   }
   ```

   The last two statements let each deploy register a new task definition
   revision that points at the new image (ECS doesn't allow narrowing
   those two actions to one resource).
7. **Policy name:** `deploy` → **Create policy**.
8. 📋 Copy the role **ARN** from the top of the role's page. It looks like
   `arn:aws:iam::123456789012:role/shared-notes-github-deploy`, with your
   account ID already in it.

### 2c. Create the `production` environment on GitHub, then push the first image

1. On GitHub, open the repo → **Settings** → **Environments** → **New
   environment** → name it `production` → **Configure environment**.
2. **Deployment protection rules:** leave **Required reviewers** off, so
   the button deploys straight away.
3. **Deployment branches and tags:** choose **Selected branches and tags**
   → **Add deployment branch or tag rule** → `main`, and add a second rule
   for tags matching `v*`. Only these can be deployed.
4. Under **Environment variables** → **Add variable**, add:

   | Name | Value |
   |---|---|
   | `AWS_REGION` | `ap-south-1` |
   | `AWS_ROLE_ARN` | the role ARN from 2b |
   | `ECR_REPOSITORY` | `shared-notes` |

   (`ECS_CLUSTER`, `ECS_SERVICE` and `APP_URL` come in Part 10b.)
5. Go to the **Actions** tab → **deploy** → **Run workflow** → branch
   `main` → **Run workflow**. It first checks that CI passed for that
   commit, so wait for the **ci** run on `main` to be green.
6. When it's green, open the image in ECR. 📋 Copy its **image tag** (the
   64-character commit ID, since this repo uses SHA-256). This is `<IMAGE_TAG>` in Part 9b, where the
   task definition starts from it.
   The ECS steps are skipped until Part 10b.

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
   * 📋 **Endpoint**, from *Connectivity & security*, like
     `notes-db.abc123xyz.ap-south-1.rds.amazonaws.com`. This is
     `<DB_ENDPOINT>` in Part 9b.
   * 📋 **Secret ARN**, from *Configuration* → *Master credentials ARN*,
     like `arn:aws:secretsmanager:ap-south-1:123456789012:secret:rds!db-…`.
     Copy it whole, to the end. This is `<DB_SECRET_ARN>` in Parts 5 and
     9b.

## Part 4b: Email for activation and password resets (Amazon SES)

The app sends three kinds of email through Amazon SES's SMTP interface: an
**activation link** when someone signs up (the account can't be used until
it's opened), a **confirmation link** when someone changes their email, and
**password-reset links**. Use the **same region** as everything else.

1. **Verify your sending domain.**
   * Go to **Amazon SES** → **Configuration → Identities** → **Create
     identity** → **Domain**, and enter `yourdomain.in`.
   * Keep **Easy DKIM** (RSA 2048-bit).
   * If the domain is in Route 53, tick **Publish DNS records to Route 53**.
     Otherwise add the three DKIM **CNAME** records SES shows at your DNS
     provider.
   * Wait for the identity status to become **Verified**, usually a few
     minutes.
   * **Keep the emails out of spam.** Gmail and Yahoo expect a DMARC
     record, and a custom MAIL FROM domain makes the bounce address match
     your domain too:
     * Open the identity → **Custom MAIL FROM domain** → **Edit** → tick
       **Use a custom MAIL FROM domain**, enter `mail`
       (making `mail.yourdomain.in`), behaviour on MX failure **Use
       default MAIL FROM domain**, tick **Publish DNS records to Route 53**
       → **Save**. That adds an MX and an SPF (TXT) record for
       `mail.yourdomain.in`. Wait for its status to be **Successful**.
     * In **Route 53** → your hosted zone → **Create record**: name
       `_dmarc`, type **TXT**, value `"v=DMARC1; p=none;"` → **Create
       records**. `p=none` only declares the policy; it never blocks mail.
     * Outside Route 53, add the same three records at your DNS provider:
       `mail` MX `10 feedback-smtp.ap-south-1.amazonses.com`, `mail` TXT
       `"v=spf1 include:amazonses.com ~all"`, and the `_dmarc` TXT above.

   > No domain yet? Create an **Email address** identity instead and click
   > the link SES emails you. Use that address as `MAIL_FROM`. In the
   > sandbox (step 2) you can then only send to addresses you've also
   > verified, which is fine for testing.
2. **Leave the sandbox.**
   * Go to **SES** → **Account dashboard** → **Request production access**.
   * Mail type: **Transactional**. Website URL: your app's URL.
   * Use case: *"Transactional email only: an account-activation link
     when a user signs up, a confirmation link when they change their
     address, and password-reset links when they ask for one. Low volume,
     no marketing."*
   * Approval usually takes under 24 hours. Until then SES delivers only to
     verified addresses.
3. **Create SMTP credentials.**
   * Go to **SES** → **SMTP settings**. 📋 Note the **SMTP endpoint**
     (`email-smtp.ap-south-1.amazonaws.com`, port **587**).
   * Click **Create SMTP credentials** → **Create user**.
   * 📋 Copy the **SMTP user name** and **SMTP password** now. They are
     shown **once**. These are not your AWS console credentials.
4. **Store them in Secrets Manager.**
   * Go to **Secrets Manager** → **Store a new secret** → **Other type of
     secret**.
   * Add the key/value pairs `username` → SMTP user name and `password` →
     SMTP password.
   * Secret name: `shared-notes/smtp` → **Store**.
   * 📋 Open the secret and copy its **Secret ARN**, like
     `arn:aws:secretsmanager:ap-south-1:123456789012:secret:shared-notes/smtp-AbCdEf`
     (AWS adds the 6-character ending). This is `<SMTP_SECRET_ARN>` in
     Parts 5 and 9b.

## Part 5: Task execution role (lets ECS pull the image and read the DB secret)

1. **IAM** → **Roles**. If `ecsTaskExecutionRole` already exists, open it
   and go to step 3.
2. Otherwise create it:
   * Click **Create role** → **AWS service** → service **Elastic Container
     Service** → use case **Elastic Container Service Task** → **Next**.
   * Attach the managed policy `AmazonECSTaskExecutionRolePolicy` →
     **Next**.
   * Name it `ecsTaskExecutionRole` → **Create role**.
3. Open the role → **Add permissions → Create inline policy → JSON**, and
   paste this. Replace the two placeholders, once each, keeping the
   quotes around them:
   * `<DB_SECRET_ARN>`: the database secret ARN from Part 4, step 8.
   * `<SMTP_SECRET_ARN>`: the SMTP secret ARN from Part 4b.

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {
         "Effect": "Allow",
         "Action": "secretsmanager:GetSecretValue",
         "Resource": ["<DB_SECRET_ARN>", "<SMTP_SECRET_ARN>"]
       }
     ]
   }
   ```
4. Name it `read-notes-secrets` → **Create policy**.
5. 📋 Copy the role ARN from the top of the role's page
   (`arn:aws:iam::123456789012:role/ecsTaskExecutionRole`, with your
   account ID).

## Part 6: Log group

**CloudWatch** → **Log groups** → **Create log group**:
* Name: `/ecs/shared-notes`
* Retention: **30 days**

Click **Create**. The app writes one JSON object per line
(`LOG_FORMAT=json`), so CloudWatch Logs Insights can filter on any field.
Useful queries (**CloudWatch** → **Logs Insights**, log group
`/ecs/shared-notes`):

```
# Errors, newest first
fields @timestamp, msg, err, request_id, user_id | filter level = "ERROR" | sort @timestamp desc

# Everything that happened in one request (a user can read the ID from the
# X-Request-Id response header in their browser's devtools; replace <id>
# with it, keeping the quotes)
fields @timestamp, level, msg | filter request_id = "<id>" | sort @timestamp asc

# Slowest API requests
fields @timestamp, method, path, status, duration_ms | filter msg = "http request" | sort duration_ms desc | limit 20

# Audit trail (admin and destructive actions)
fields @timestamp, action, actor_username, note, user | filter msg = "audit" | sort @timestamp desc
```

## Part 7: HTTPS certificate

1. **Certificate Manager (ACM)** in the **same region** → **Request** →
   **Request a public certificate**.
2. **Domain name:** for example `notes.yourdomain.in`. Choose **DNS
   validation** → **Request**.
3. Open the certificate and click **Create records in Route 53** (the zone
   from Part 0) → **Create records**.
4. Wait until the status is **Issued**, usually 5–30 minutes.

> Domain not ready yet? You can run on the load balancer's
> `http://…elb.amazonaws.com` address for testing. In that case:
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
2. Replace everything with the JSON below, then fill in these values.
   Keep the quotes around each one.

   | Replace | With | Times |
   |---|---|---|
   | `<ACCOUNT_ID>` | your 12-digit account ID, no dashes | 1 |
   | `<ECR_URI>` | the repository URI from Part 1 | 1 |
   | `<IMAGE_TAG>` | the image tag (commit ID) from Part 2c, step 6 | 1 |
   | `<DB_ENDPOINT>` | the database endpoint from Part 4, step 8 | 1 |
   | `<DB_SECRET_ARN>` | the database secret ARN from Part 4, step 8 | 2 |
   | `<SMTP_SECRET_ARN>` | the SMTP secret ARN from Part 4b | 2 |
   | `<YOUR_EMAIL>` | the email you'll register your admin account with | 1 |
   | `notes.yourdomain.in` | the app's address (`APP_BASE_URL`) | 1 |
   | `yourdomain.in` | your domain, in `MAIL_FROM` | 1 |

   * `<ECR_URI>:<IMAGE_TAG>` ends up like
     `123456789012.dkr.ecr.ap-south-1.amazonaws.com/shared-notes:3f9c2e1…` (the full 64-character ID).
     Later deploys create new revisions of this task definition with the
     new image, keeping everything else.
   * Each secret line keeps its ending:
     `"<DB_SECRET_ARN>:username::"` becomes
     `"arn:aws:secretsmanager:…:secret:rds!db-…:username::"`.
   * `APP_BASE_URL` is the address people use (it goes into activation,
     email-change and reset emails). Without a domain, use `http://`
     followed by the load balancer's DNS name from Part 8b, step 8.
   * `MAIL_FROM` must use the domain or address you verified in SES.
     Its `<` and `>` are part of the email format: keep them. Searching
     for `<` should find only that line.
3. Set `SECURE_COOKIES` to `"false"` **only** if you skipped HTTPS.
   * `LOG_LEVEL` can be `debug` while you investigate a problem (more
     detail, more log volume), then back to `info`. Changing it means a new
     task definition revision and a redeploy.
   * `UNACTIVATED_ACCOUNT_TTL_DAYS`: sign-ups never activated (and owning
     no notes) are deleted after this many days, which frees the username.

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
      "image": "<ECR_URI>:<IMAGE_TAG>",
      "essential": true,
      "portMappings": [{ "containerPort": 8080, "protocol": "tcp" }],
      "environment": [
        { "name": "DB_HOST", "value": "<DB_ENDPOINT>" },
        { "name": "DB_NAME", "value": "notes" },
        { "name": "DB_SSLMODE", "value": "require" },
        { "name": "TRUST_PROXY", "value": "true" },
        { "name": "SECURE_COOKIES", "value": "true" },
        { "name": "MAX_EDITORS_PER_NOTE", "value": "10" },
        { "name": "ADMIN_EMAILS", "value": "<YOUR_EMAIL>" },
        { "name": "APP_BASE_URL", "value": "https://notes.yourdomain.in" },
        { "name": "SMTP_HOST", "value": "email-smtp.ap-south-1.amazonaws.com" },
        { "name": "SMTP_PORT", "value": "587" },
        { "name": "MAIL_FROM", "value": "Shared Notes <no-reply@yourdomain.in>" },
        { "name": "LOG_LEVEL", "value": "info" },
        { "name": "LOG_FORMAT", "value": "json" },
        { "name": "UNACTIVATED_ACCOUNT_TTL_DAYS", "value": "7" }
      ],
      "secrets": [
        { "name": "DB_USER", "valueFrom": "<DB_SECRET_ARN>:username::" },
        { "name": "DB_PASSWORD", "valueFrom": "<DB_SECRET_ARN>:password::" },
        { "name": "SMTP_USERNAME", "valueFrom": "<SMTP_SECRET_ARN>:username::" },
        { "name": "SMTP_PASSWORD", "valueFrom": "<SMTP_SECRET_ARN>:password::" }
      ],
      "logConfiguration": {
        "logDriver": "awslogs",
        "options": {
          "awslogs-group": "/ecs/shared-notes",
          "awslogs-region": "ap-south-1",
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
> `ADMIN_EMAILS`. Separate several with commas. The account becomes an
> admin when it **activates** with the link sent to that email at sign-up
> (so SES must be working), or at the next deploy if it already has. From
> the **Admin** page you can then make other users Admin, Premium or
> Standard, so you don't need to edit the task definition for each one.

> The app creates its tables automatically on first start (embedded
> migrations), so you don't need to run any SQL by hand. The logs show a
> `migration applied` line for each one.

> **Upgrading an existing deployment?** From this version, accounts that
> never verified their email are signed out and must activate: on the
> sign-in page they get **Send a new activation link**. Make sure SES works
> (Part 4b) **before** deploying, including for your own admin account if
> you never verified it.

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

### 10b. Connect the deploy button to the service

In GitHub → **Settings** → **Environments** → `production`, add three more
environment variables:

| Name | Value |
|---|---|
| `ECS_CLUSTER` | `notes-cluster` |
| `ECS_SERVICE` | `notes-service` |
| `APP_URL` | `https://notes.yourdomain.in` (no trailing slash) |

### 10c. Deploying (the button) and rolling back

**To deploy:** merge or push to `main`, wait for **ci** to go green, then
GitHub → **Actions** → **deploy** → **Run workflow** → branch `main` →
**Run workflow**. The run:

1. refuses commits whose CI didn't pass;
2. builds the image tagged with the commit ID (or reuses it if that commit
   was built before) and pushes it to ECR;
3. registers a new task definition revision with that image and updates
   the service; ECS stops the old task and starts the new one (users see
   "Reconnecting…" for about a minute; their edits are kept);
4. waits until `APP_URL/healthz` reports the new commit as `version`.

The run page links to the live URL and shows the commit and image in its
summary. To release a named version, push a tag first (`git tag v1.4.0 &&
git push origin v1.4.0`) and pick it under **Use workflow from**.

**To roll back:** **Run workflow** again with the **commit** field set to
the commit that was live before (the previous run's summary shows it, and
`/healthz` shows what's live now). The full ID or a short one (`70b3a59`)
both work, as long as the commit is in the history of the branch or tag
picked under **Use workflow from** (normally `main`). The image is already in ECR, so it
deploys in a couple of minutes.

> **Rollbacks across database changes.** The app migrates the database
> forward when it starts, and old versions don't undo that. Rolling back
> past a release that added a migration (a new file in `migrations/`) can
> break the old version. Fix forward instead, or restore the RDS snapshot
> taken before that deploy.

If a new version fails its health checks, the ECS **deployment circuit
breaker** (Part 10, step 3) puts the previous revision back by itself and
the run fails.

## Part 11: DNS

1. **Route 53** → **Hosted zones** → `yourdomain.in` → **Create record**.
2. Record name `notes`, type **A**, turn **Alias** on.
3. Route traffic to **Alias to Application and Classic Load Balancer** →
   **Asia Pacific (Mumbai)** → `notes-alb` → **Create records**.
4. Optional: also send `yourdomain.in` itself (record name empty) to the
   same load balancer, and add it to the certificate in Part 7.

`https://notes.yourdomain.in` works from anywhere, India included, usually
within a few minutes.

## Part 12: Verify

1. Open `https://notes.yourdomain.in/healthz` (with your domain), or, if
   you have none, `http://` + the load balancer's DNS name (Part 8b) +
   `/healthz`. You should see `{"ok":true,…}`.
2. Open the site and register **two** accounts, using a second browser or a
   private window for the second one. Registration needs a **username and
   an email**; accounts then sign in with the username.
   * Registering doesn't sign you in. Each account gets an **Activate your
     Shared Notes account** email; signing in before opening it shows
     "isn't activated yet".
   * Open each link, then sign in. If an email is in `ADMIN_EMAILS`, that
     account sees the **Admin** link.
3. With account A, create a note → **Share** → enter B's **username**,
   choose **Can view** → **Invite**.
4. Open the same note as B: it says **View only** and can't be typed in,
   but A's typing appears within a fraction of a second. In A's share
   dialog switch B to **Can edit**: B's editor unlocks without reloading,
   and both can type, with avatars at the top right.
5. Sign out, click **Forgot password?** and enter your (verified) email. The email
   should arrive within a minute. Its link lets you set a new password,
   and it also reminds you of your username. While SES is still in the
   sandbox, this works only for verified addresses.
6. Check the logs: **CloudWatch** → **Log groups** → `/ecs/shared-notes`.
   You should see `starting`, `migration applied`, `listening`, and one
   `http request` line per API call, each with a `request_id`.

## Part 13: Recommended extras (optional)

* **Alarms** (CloudWatch → Alarms → Create alarm), sent to an SNS email
  topic:
  * **Application errors.** First create a metric filter: **Log groups** →
    `/ecs/shared-notes` → **Metric filters** → **Create metric filter**,
    pattern `{ $.level = "ERROR" }`, namespace `SharedNotes`, metric
    `AppErrors`, value `1`. Then alarm on `AppErrors` ≥ 1 over 5 minutes.
  * ALB `HTTPCode_Target_5XX_Count` > 10 over 5 minutes.
  * Target group `UnHealthyHostCount` ≥ 1 for 3 minutes.
  * RDS `CPUUtilization` > 80% for 15 minutes.
  * RDS `FreeStorageSpace` < 2 GB.
  * RDS `WriteLatency` > 0.02 s (20 ms) for 10 minutes. Live editing
    writes one row per batched keystroke update (DESIGN.md §8.1), so slow
    writes show up as "Saving…" lingering for everyone. The RDS
    **Monitoring** tab's `WriteIOPS` graph shows that write load.
* **AWS WAF** on the ALB with the *Core rule set* and a rate-based rule,
  for extra brute-force protection.
* **Budgets:** set up in Part 0b. Revisit the amount if you keep the app
  running.

## Costs (approximate, Mumbai `ap-south-1`, on-demand)

| Item | ≈ $/month |
|---|---|
| Fargate, 0.5 vCPU / 1 GB, 24×7 | 15–18 |
| Application Load Balancer (base plus light LCU usage) | 17–21 |
| RDS db.t4g.micro Single-AZ + 20 GB gp3 | 14–16 |
| Public IPv4 addresses (ALB ×2, task ×1) | 11 |
| Secrets Manager (2 secrets), ECR, CloudWatch Logs | 2–3 |
| Route 53 hosted zone | 0.50 |
| Amazon SES ($0.10 per 1,000 emails) | < 1 |
| **Total** | **≈ 60–75** |
| Domain (yearly) | `.in` ≈ ₹600–1,000 at an Indian registrar; `.com` ≈ $14 in Route 53 |

Multi-AZ RDS adds about $13. Check the AWS Pricing Calculator for your
region.

**Short trial (7 days).** Almost everything above is charged by the hour,
so 7 days costs about 7/30 of the total: **roughly $14–18**. Not charged
by the hour:
* the Route 53 hosted zone: **$0.50**, charged for the whole month;
* the domain: a **yearly** fee, not refunded if you stop early.

After a teardown (below), only these keep charging, and only if you keep
them: an RDS snapshot (about $2/month for 20 GB) and the hosted zone
($0.50/month).

## Troubleshooting

| Symptom | Likely cause and fix |
|---|---|
| Task stops right after starting, and the logs mention `database unreachable` | `notes-db-sg` doesn't allow 5432 from `notes-app-sg`, or `DB_HOST` is wrong |
| Task can't start: `CannotPullContainerError` | Public IP is off on the service, or the image doesn't exist (run the deploy workflow) |
| `ResourceInitializationError … secrets` | `ecsTaskExecutionRole` is missing the inline policy for the secret ARN |
| Logs repeat `another instance is serving; waiting…` | The deployment settings aren't min 0% / max 100% (Part 10 step 3). Fix them and redeploy |
| ALB returns 502/503 | The target isn't healthy yet. Check the target group health and the task logs |
| You sign in, then appear signed out immediately | `SECURE_COOKIES=true` while you're browsing over plain HTTP |
| "Your account isn't activated yet" | Open the link in the **Activate your Shared Notes account** email, or click **Send a new activation link** on the sign-in page (once a minute). If no email arrives, see the "No … email arrives" row |
| No **Admin** link in the sidebar | Your account isn't activated with that email yet, your email isn't in `ADMIN_EMAILS` (it's case-insensitive and must match exactly), or the service hasn't been redeployed since you added it |
| Live editing shows "Reconnecting…" forever | A proxy or firewall between you and the ALB is blocking WebSockets. Check the browser devtools Network → WS tab |
| "Saving…" stays up for seconds while editing | Database writes are slow. Check RDS `WriteLatency` and `CPUUtilization` (Monitoring tab). On `db.t4g.micro`, sustained high CPU means burst credits ran out: move to `db.t4g.small` |
| No reset, activation or email-change email arrives | Reset emails go only to an activated account's email. Search the logs for `level = "ERROR"` around that time (`activation email failed`, `password reset request failed`). Common causes: SES is still in the **sandbox** (the recipient isn't verified), `MAIL_FROM` isn't a verified identity, wrong SMTP credentials (these are SES SMTP credentials, not IAM access keys), or `SMTP_HOST` is in a different region from the identity. The log line `SMTP_HOST not set` means emails aren't sent at all |
| A user reports an error | Ask for the `X-Request-Id` of the failing request (browser devtools → Network → the request → Response headers), then run the "Everything that happened in one request" query from Part 6 |
| Reset link points to `localhost` | Set `APP_BASE_URL` in the task definition and redeploy |
| GitHub deploy fails with `Not authorized to perform sts:AssumeRoleWithWebIdentity` | The role's trust policy `sub` doesn't match the job's identity. Open the failed run's page: its **OIDC identity** notice shows the exact `sub` (and the role ARN) the job presented. Paste that `sub` into the trust policy (Part 2b step 5). Also check that the identity provider's audience is `sts.amazonaws.com` |
| Deploy fails at "Check out" with "isn't in the history of" | The rollback commit isn't on the branch or tag picked under **Use workflow from**. Pick the one that contains it |
| Deploy stops at "CI has not passed" | The commit hasn't got a green **ci** run. Push it to `main` (or open a PR), wait for CI, then run the deploy again |
| Deploy can't be started from a branch | The `production` environment only allows `main` and `v*` tags (Part 2c). Merge to `main` first |
| Deploy fails at "Deploy to ECS" with `AccessDenied` on `RegisterTaskDefinition` or `iam:PassRole` | The deploy role's inline policy is missing the last two statements of Part 2b |
| Deploy fails at "Check the live version" | The service is still running the old version: a health check failed and the circuit breaker rolled back. Check the ECS service **Deployments** tab and the task logs |
| `notes.yourdomain.in` doesn't resolve | The registrar's nameservers don't match the hosted zone's four NS values (Part 0), or the Alias record is missing (Part 11) |

## Tearing it down

Delete in this order: each step frees what the next one depends on. The
**bold** note says what it stops billing. Stay in **`ap-south-1`**.

1. **Keep the data?** **RDS** → `notes-db` → **Actions** → **Take
   snapshot**. It costs about $2/month for 20 GB until you delete it. Skip
   this if the trial data doesn't matter.
2. **GitHub:** repository **Settings** → **Environments** → delete
   `production` (or its variables), so the deploy button can't recreate
   anything.
3. **Route 53:** in the hosted zone, delete the `notes` alias record.
4. **ECS:** **Clusters** → `notes-cluster` → **Services** → `notes-service` →
   **Update** → desired tasks **0** → then **Delete service**. Then delete
   the cluster. Deregistering the task definition revisions is free and
   optional. **Stops Fargate and the task's public IP.**
5. **Load balancer:** **EC2** → **Load balancers** → delete `notes-alb`;
   then **Target groups** → delete `notes-tg`. **Stops the ALB and its two
   public IPs.**
6. **RDS:**
   * `notes-db` → **Modify** → untick **deletion protection** → **Apply
     immediately**.
   * **Actions** → **Delete**: choose whether to create a final snapshot,
     **untick "Retain automated backups"**, confirm. **Stops RDS.**
   * **Secrets Manager:** check that the RDS-managed secret (`rds!db-…`) is
     gone. Delete `shared-notes/smtp` too (**Actions** → **Delete
     secret**; AWS waits at least 7 days before it's removed). **Stops
     $0.40/month per secret.**
7. **ECR:** delete the `shared-notes` repository (type `delete` to remove
   its images too). **Stops image storage.**
8. **CloudWatch:** delete the `/ecs/shared-notes` log group, its metric
   filter, any alarms from Part 13, and their **SNS** topic and
   subscription. **Stops log storage.**
9. **Free, but tidy up** (in this order):
   * **ACM:** delete the certificate (possible once the ALB is gone).
   * **SES:** delete the domain or email identities. **IAM** → **Users**:
     delete the `ses-smtp-user…` user that Part 4b created (its access key
     is the SMTP password).
   * **EC2** → **Security groups:** delete `notes-alb-sg`, `notes-app-sg`
     and `notes-db-sg`. If one refuses, a network interface still uses it:
     wait a few minutes after steps 4–6.
   * **IAM** → **Roles:** delete `shared-notes-github-deploy`, and
     `ecsTaskExecutionRole` if nothing else uses it. **Identity
     providers:** delete `token.actions.githubusercontent.com`.
10. **Domain and DNS** (only if you won't use the domain again soon):
    * Delete the remaining records in the hosted zone, then the **hosted
      zone** itself. **Stops $0.50/month.** If you bought the domain in
      Route 53, it keeps its registration; its DNS simply stops resolving.
    * Turn **auto-renew off** if you don't want the domain next year (a
      registration can't be refunded).
11. **Check that nothing is left:**
    * **Resource Groups & Tag Editor** → **Tag Editor**, region
      `ap-south-1`, resource types **All supported resource types** →
      **Search resources**. Nothing from this guide should be listed.
    * **EC2** → **Network interfaces** (none from ECS, the ALB or RDS) and
      **Elastic IPs** (none).
    * **RDS** → **Snapshots** and **Automated backups**: only what you
      chose to keep.
    * **The next day:** **Billing and Cost Management** → **Bills**, and
      **Cost Explorer** grouped by **Service**. New charges should be only
      the hosted zone (if kept) and any snapshot you kept.
    * Keep the Part 0b budget for a month to catch anything missed, then
      delete it if you like.
