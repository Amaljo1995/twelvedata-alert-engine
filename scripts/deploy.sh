#!/usr/bin/env bash
set -e

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

# Configuration with defaults
FLY_APP_NAME="${FLY_APP_NAME:-td-alerts-amaljose}"
FLY_REGION="${FLY_REGION:-fra}"
ENV_FILE="${ENV_FILE:-.env}"

echo "================================================"
echo "  Alert Engine Deployment Script"
echo "================================================"
echo ""

# Function to print colored output
print_success() {
    echo -e "${GREEN}✓${NC} $1"
}

print_error() {
    echo -e "${RED}✗${NC} $1"
}

print_info() {
    echo -e "${YELLOW}ℹ${NC} $1"
}

# Check if flyctl is installed
echo "Checking flyctl installation..."
if ! command -v flyctl &> /dev/null; then
    print_error "flyctl not found"
    echo ""
    echo "Install with:"
    echo "  curl -L https://fly.io/install.sh | sh"
    echo ""
    echo "Or on macOS:"
    echo "  brew install flyctl"
    exit 1
fi
print_success "flyctl found ($(flyctl version))"

# Check authentication
echo "Checking authentication..."
if [ -n "$FLY_API_TOKEN" ]; then
    print_info "Using FLY_API_TOKEN from environment"
    export FLYCTL_AUTH_TOKEN="$FLY_API_TOKEN"
elif ! flyctl auth whoami &> /dev/null; then
    print_error "Not authenticated"
    echo ""
    echo "Login with:"
    echo "  flyctl auth login"
    echo ""
    echo "Or set FLY_API_TOKEN environment variable"
    exit 1
fi
print_success "Authenticated as: $(flyctl auth whoami 2>/dev/null || echo 'token-auth')"

# Check if app exists
echo "Checking if app exists..."
if flyctl apps list 2>/dev/null | grep -q "^${FLY_APP_NAME}"; then
    print_success "App ${FLY_APP_NAME} exists"
    APP_EXISTS=true
else
    print_info "App ${FLY_APP_NAME} does not exist, will create"
    APP_EXISTS=false
fi

# Create app if needed
if [ "$APP_EXISTS" = false ]; then
    echo "Creating app ${FLY_APP_NAME} in region ${FLY_REGION}..."
    
    # Check if fly.toml exists
    if [ -f "fly.toml" ]; then
        # Update app name in fly.toml
        sed -i.bak "s/^app = .*/app = \"${FLY_APP_NAME}\"/" fly.toml
        sed -i.bak "s/^primary_region = .*/primary_region = \"${FLY_REGION}\"/" fly.toml
        rm -f fly.toml.bak
        
        # Launch with existing config
        flyctl launch --name "${FLY_APP_NAME}" \
                     --region "${FLY_REGION}" \
                     --no-deploy \
                     --copy-config \
                     --yes \
                     2>&1 | grep -v "WARN" || true
    else
        # Create new app
        flyctl apps create "${FLY_APP_NAME}" \
                          --org personal \
                          2>&1 | grep -v "WARN" || true
    fi
    
    print_success "App created"
fi

# Set secrets from .env if it exists
if [ -f "$ENV_FILE" ]; then
    echo "Setting secrets from ${ENV_FILE}..."
    
    # Filter out comments and empty lines, format for fly secrets import
    grep -v '^#' "$ENV_FILE" | grep -v '^$' | while IFS='=' read -r key value; do
        # Skip non-secret config (these go in fly.toml [env])
        case "$key" in
            HTTP_ADDR|HTTP_PORT|PORT|ENGINE_WORKERS|ENGINE_BUFFER_SIZE|DELIVERY_WORKERS|PERSISTENCE_TYPE|METRICS_ENABLED|LOG_LEVEL|FEED_TYPE|SYNTHETIC_*)
                # These are non-secret config
                ;;
            *)
                # These are secrets (API keys, URLs, etc.)
                echo "${key}=${value}"
                ;;
        esac
    done > /tmp/fly-secrets-$$.txt
    
    if [ -s /tmp/fly-secrets-$$.txt ]; then
        flyctl secrets import --app "${FLY_APP_NAME}" < /tmp/fly-secrets-$$.txt 2>&1 | grep -v "WARN" || true
        rm -f /tmp/fly-secrets-$$.txt
        print_success "Secrets imported"
    else
        print_info "No secrets to import"
    fi
else
    print_info "No ${ENV_FILE} file found, skipping secrets"
fi

# Deploy
echo "Deploying to Fly.io..."
echo ""

flyctl deploy --app "${FLY_APP_NAME}" \
             --ha=false \
             --remote-only \
             --strategy rolling

echo ""
print_success "Deployment complete"

# Get app URL
APP_URL="https://${FLY_APP_NAME}.fly.dev"
echo ""
echo "================================================"
echo "  Deployment Successful!"
echo "================================================"
echo ""
echo "App URL: ${APP_URL}"
echo "Dashboard: ${APP_URL}"
echo "Health: ${APP_URL}/healthz"
echo "Metrics: ${APP_URL}/metrics"
echo ""

# Test health endpoint
echo "Testing health endpoint..."
sleep 5  # Give app time to start

HTTP_CODE=$(curl -s -o /dev/null -w "%{http_code}" "${APP_URL}/healthz" || echo "000")

if [ "$HTTP_CODE" = "200" ]; then
    print_success "/healthz returned 200"
    echo ""
    print_success "App is healthy and running!"
    echo ""
    echo "Quick commands:"
    echo "  View logs:    flyctl logs --app ${FLY_APP_NAME}"
    echo "  Open app:     flyctl open --app ${FLY_APP_NAME}"
    echo "  SSH:          flyctl ssh console --app ${FLY_APP_NAME}"
    echo "  Status:       flyctl status --app ${FLY_APP_NAME}"
    echo ""
else
    print_error "/healthz returned ${HTTP_CODE}"
    echo ""
    echo "Check logs:"
    echo "  flyctl logs --app ${FLY_APP_NAME}"
    echo ""
    exit 1
fi
