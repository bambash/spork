// CI for Spork on Varroa. The organisation folder finds this file and runs it
// for main and for every pull request.
//
//   Web      npm ci, licence check of the packages, typecheck, lint, unit
//            tests, production build
//   Go       generated-file check, licence check of the modules, vet (host
//            and windows/arm64), lint, race tests, then the windows/arm64
//            release build with CGO off
//   Publish  main only: the rolling pre-release "latest"
//
// The agents are Linux. The Windows binaries are compiled and checked
// statically here, and never run. Windows-only behaviour is tested on an
// RTX Spark with tools/preflight.ps1 before a pull request is merged.
pipeline {
    agent none
    options {
        timeout(time: 45, unit: 'MINUTES')
        disableConcurrentBuilds(abortPrevious: true)
    }
    environment {
        APP = 'spork'
        MODULE = 'spork'
        WEB_DIST = 'internal/webui/dist'
        GOLANGCI_VERSION = 'v2.12.2'
        GOFLAGS = '-p=2'
        CI = 'true'
    }
    stages {
        stage('Web') {
            // A branch with an open pull request has two jobs. Build main and
            // pull requests only, so the work is not done twice.
            when { beforeAgent true; anyOf { branch 'main'; changeRequest() } }
            agent { label 'sbsoftware-web' }
            options { retry(count: 2, conditions: [kubernetesAgent()]) }
            steps {
                container('web') {
                    sh '''#!/bin/bash
                        set -euo pipefail
                        node --version
                        npm --version
                        cd web
                        npm ci --no-audit --no-fund
                        python3 ../tools/notices.py web --check
                        npm run check
                        npm test
                        npm run build
                        test -f ../internal/webui/dist/index.html
                    '''
                }
                stash name: 'web-dist', includes: 'internal/webui/dist/**'
            }
        }

        stage('Go') {
            when { beforeAgent true; anyOf { branch 'main'; changeRequest() } }
            agent { label 'sbsoftware-golang' }
            options { retry(count: 2, conditions: [kubernetesAgent()]) }
            stages {
                stage('Prepare') {
                    steps {
                        // A reused pod can hold files of an earlier build that
                        // the agent user cannot replace.
                        container('golang') {
                            sh 'rm -rf "$WEB_DIST" dist'
                        }
                        unstash 'web-dist'
                        container('golang') {
                            sh '''#!/bin/bash
                                set -euo pipefail
                                git config --global --add safe.directory '*'
                                go version
                                # The module proxy sometimes drops a connection.
                                for attempt in 1 2 3 4 5; do
                                    if go mod download; then break; fi
                                    echo "go mod download failed (attempt ${attempt}); trying again"
                                    sleep $((attempt * 15))
                                done
                            '''
                        }
                    }
                }
                stage('Generated files') {
                    steps {
                        container('golang') {
                            // The script runs the generators again after a
                            // failure: a generator is downloaded when it runs.
                            sh 'bash tools/check-generated.sh'
                        }
                    }
                }
                stage('Licences') {
                    steps {
                        container('golang') {
                            // The check reads the module cache that Prepare
                            // filled. It makes no network request.
                            sh '''#!/bin/bash
                                set -euo pipefail
                                python3 -m unittest discover -s tools -p 'test_notices.py'
                                python3 tools/notices.py go --check
                            '''
                        }
                    }
                }
                stage('Vet') {
                    steps {
                        container('golang') {
                            sh '''#!/bin/bash
                                set -euo pipefail
                                test -z "$(gofmt -l cmd internal)" || { echo "gofmt needed:"; gofmt -l cmd internal; exit 1; }
                                go vet ./...
                                GOOS=windows GOARCH=arm64 go vet ./...
                            '''
                        }
                    }
                }
                stage('Lint') {
                    steps {
                        container('golang') {
                            sh '''#!/bin/bash
                                set -euo pipefail
                                retry() {
                                    for attempt in 1 2 3 4 5; do
                                        if "$@"; then return 0; fi
                                        echo "attempt ${attempt} failed: $* -- trying again"
                                        sleep $((attempt * 15))
                                    done
                                    "$@"
                                }
                                retry go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_VERSION}"
                                LINT="$(go env GOPATH)/bin/golangci-lint"
                                "$LINT" run --timeout=20m
                                GOOS=windows GOARCH=arm64 "$LINT" run --timeout=20m
                            '''
                        }
                    }
                }
                stage('Test') {
                    steps {
                        container('golang') {
                            // The race detector needs cgo. Leave CGO_ENABLED alone here.
                            sh 'go test -race -failfast -timeout=20m ./...'
                        }
                    }
                }
                stage('Build') {
                    steps {
                        container('golang') {
                            sh '''#!/bin/bash
                                set -euo pipefail
                                export DEBIAN_FRONTEND=noninteractive
                                if ! command -v zip >/dev/null; then
                                    apt-get update -qq >/dev/null
                                    apt-get install -y -qq --no-install-recommends zip >/dev/null
                                fi

                                SHA=$(git rev-parse HEAD)
                                VERSION="0.0.0-ci.${BUILD_NUMBER}+${SHA:0:8}"
                                DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)
                                LDFLAGS="-s -w -X ${MODULE}/internal/version.Version=${VERSION} -X ${MODULE}/internal/version.Commit=${SHA} -X ${MODULE}/internal/version.Date=${DATE}"

                                rm -rf dist && mkdir -p dist/stage dist/out
                                for cmd in cmd/*/; do
                                    name=$(basename "$cmd")
                                    CGO_ENABLED=0 GOOS=windows GOARCH=arm64 \
                                        go build -trimpath -ldflags "$LDFLAGS" -o "dist/stage/${name}.exe" "./cmd/${name}"
                                done
                                CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o dist/spork-linux ./cmd/spork

                                # The agents cannot run a Windows binary. Check its form instead.
                                for f in dist/stage/*.exe; do
                                    [ "$(head -c2 "$f")" = "MZ" ] || { echo "$f is not a Windows program" >&2; exit 1; }
                                    go version -m "$f" | grep -q 'GOOS=windows'
                                    go version -m "$f" | grep -q 'GOARCH=arm64'
                                done
                                # The same source built for the agent must start.
                                dist/spork-linux version

                                cp README.md LICENSE NOTICE dist/stage/
                                (cd dist/stage && zip -q -9 "../out/${APP}-windows-arm64.zip" ./*)
                                (cd dist/out && sha256sum -- * > SHA256SUMS && cat SHA256SUMS && ls -l)
                                echo "$VERSION" > dist/out/VERSION
                            '''
                        }
                        archiveArtifacts artifacts: 'dist/out/*', fingerprint: true
                        stash name: 'release', includes: 'dist/out/*'
                    }
                }
            }
        }

        stage('Publish latest') {
            when { beforeAgent true; branch 'main' }
            agent { label 'sbsoftware-golang' }
            // The script deletes the release and makes it again, so a second try is safe.
            options { retry(count: 2, conditions: [kubernetesAgent()]) }
            steps {
                container('golang') { sh 'rm -rf dist' }
                unstash 'release'
                container('golang') {
                    withCredentials([usernamePassword(credentialsId: 'forgejo-ci', usernameVariable: 'FORGEJO_USER', passwordVariable: 'FORGEJO_TOKEN')]) {
                        sh '''#!/bin/bash
                            set -euo pipefail
                            export DEBIAN_FRONTEND=noninteractive
                            if ! command -v jq >/dev/null; then
                                apt-get update -qq >/dev/null
                                apt-get install -y -qq --no-install-recommends jq curl ca-certificates >/dev/null
                            fi
                            git config --global --add safe.directory '*'
                            (cd dist/out && sha256sum -c SHA256SUMS)
                            RELEASE_NOTE="Version $(cat dist/out/VERSION). Built by Varroa: $JOB_NAME, build $BUILD_NUMBER." \
                                bash tools/publish-release.sh dist/out "$(git rev-parse HEAD)"
                        '''
                    }
                }
            }
        }
    }
}
