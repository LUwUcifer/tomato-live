# Deploying to the cloud (AWS)

This puts the whole project on one EC2 instance with HTTPS. These steps have not
yet been run end to end, so expect to adjust something on the first try.

## 0. What you need

- An AWS account. Set a budget alert first (Billing → Budgets). The instance,
  disk, public IP and S3 storage are all billed; check current prices.
- The project in a GitHub repository
- A laptop with Docker, `curl`, `rsync` and `osmium` (`brew install osmium-tool`
  or `apt install osmium-tool`; on Windows use WSL) to build the map
- Optional: an Anthropic API key from console.anthropic.com

Use one region throughout. For India, `ap-south-1` (Mumbai).

## 1. Create the S3 bucket and role

1. **S3 → Create bucket**, for example `tomato-backups-yourname`. Keep "Block all
   public access" on.
2. **IAM → Roles → Create role**, trusted entity **EC2**. Name it `tomato-ec2`
   and add this inline policy with your bucket name:

        {
          "Version": "2012-10-17",
          "Statement": [{
            "Effect": "Allow",
            "Action": "s3:PutObject",
            "Resource": "arn:aws:s3:::tomato-backups-yourname/*"
          }]
        }

## 2. Launch the server

**EC2 → Launch instance**:

| Setting | Value |
| --- | --- |
| Image | Ubuntu Server 24.04 LTS, **64-bit (Arm)** |
| Type | `t4g.medium` (2 vCPU, 4 GB) |
| Key pair | Create one and download the `.pem` file |
| Disk | 30 GB gp3 |
| IAM instance profile | `tomato-ec2` (under Advanced details) |

Security group, inbound:

| Port | Source |
| --- | --- |
| 22 (SSH) | Your IP only |
| 80 and 443 | Anywhere |

Do not open 8080, 5432, 6379 or 5000.

Then **Elastic IPs → Allocate → Associate** with the instance.

`t4g` instances are burstable. Long load tests can use extra CPU credits, which
may be charged.

## 3. Point a domain at it

At duckdns.org, sign in, create a subdomain and set its IP to your Elastic IP.
Check it before going on, because HTTPS certificates depend on it:

    nslookup yourname.duckdns.org

## 4. Prepare the server

    chmod 400 key.pem
    ssh -i key.pem ubuntu@yourname.duckdns.org

    git clone https://github.com/YOU/tomato-live.git
    cd tomato-live
    sudo scripts/setup-ec2.sh
    mkdir -p data/osrm

The script installs Docker, the AWS CLI and `make`, adds swap and schedules the
nightly backup.

## 5. Configure

    cp .env.example .env
    chmod 600 .env
    openssl rand -hex 32     # for JWT_SECRET
    openssl rand -hex 16     # for POSTGRES_PASSWORD
    nano .env

| Variable | Value |
| --- | --- |
| `POSTGRES_PASSWORD` | The second random string |
| `DATABASE_URL` | Replace `change-me` with the same string |
| `JWT_SECRET` | The first random string |
| `WEBHOOK_SECRET` | `whsec_aiopen_r2_test` |
| `DOMAIN` | `yourname.duckdns.org`, without `https://` |
| `BACKUP_BUCKET` | Bucket name, without `s3://` |
| `ADMIN_EMAIL`, `ADMIN_PASSWORD` | Your admin login |
| `ANTHROPIC_API_KEY` | Optional |
| `ENABLE_EVAL_HOOKS` | `true` for evaluation |

## 6. Build the map (on your laptop)

Choose the area as `west,south,east,north` and the Geofabrik extracts that cover
it. This example is Delhi NCR, which spans two extracts. Run it in your local
clone. The downloads are several hundred MB.

    OSRM_IMAGE=ghcr.io/project-osrm/osrm-backend:v6.0.0 \
    BBOX=76.8,28.2,77.8,28.9 \
    PBF_URLS="https://download.geofabrik.de/asia/india/northern-zone-latest.osm.pbf https://download.geofabrik.de/asia/india/central-zone-latest.osm.pbf" \
    scripts/prepare-osrm.sh

    rsync -av -e "ssh -i key.pem" data/osrm/city.osrm* \
      ubuntu@yourname.duckdns.org:tomato-live/data/osrm/

## 7. Start

On the server:

    sudo make up
    sudo docker compose ps
    sudo docker compose logs -f app caddy

The first build takes a few minutes. All five services should stay up.

## 8. Check it

1. Open `https://yourname.duckdns.org/docs`.
2. From your laptop:

        go run ./cmd/simulator -base https://yourname.duckdns.org -orders 5 -riders 5

3. Confirm OSRM answers (on the server):

        sudo docker compose logs osrm | tail

   The simulator passes even without OSRM, so look here for requests or errors.
4. Full load: add `-orders 300 -riders 100 -window 2m`. Then on the server:

        sudo docker compose exec -T postgres psql -U tomato tomato < scripts/verify.sql

   Every `bad` count must be 0.
5. Backup: `sudo scripts/backup.sh`, then look for the file in S3.

## 9. Updating

    git pull
    sudo make up

Database changes are applied when the app starts.

## 10. Restore

Download the dump from the S3 console, copy it to the server with `scp`, then:

    sudo docker compose stop app
    sudo docker compose exec -T postgres pg_restore -U tomato -d tomato --clean --if-exists < restore.dump
    sudo docker compose start app

This replaces the current data.

## 11. After evaluation

Set `ENABLE_EVAL_HOOKS=false`, change `JWT_SECRET` and run `sudo make up`. While
the hooks are on, anyone can create accounts.

To stop paying: terminate the instance, release the Elastic IP, and delete the
disk if it remains and the bucket if you no longer need the backups.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| No HTTPS | DNS points at the Elastic IP, ports 80 and 443 are open, `docker compose logs caddy` |
| 502 from Caddy | `docker compose logs app`; often a password mismatch in `.env` |
| Password changed but login fails | Postgres keeps the first password in its volume. On an empty install only, `sudo docker compose down -v` (deletes all data) |
| `osrm` restarting | `ls data/osrm`; the map must be built with the same OSRM version |
| Build runs out of memory | `swapon --show` should list `/swapfile` |
| Backup fails with access denied | Instance role attached, bucket name in policy and `.env` match |
