# 等价于根 Makefile 的 `make gen`（Windows 没有 make）。契约改动后运行：
#   pwsh -NoProfile -File taihang\scripts\gen.ps1
# 产物：backend/internal/transport/errcode/errcode_gen.go、apigen/api_gen.go、packages/api-client/src/generated/api.ts
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$env:TEMP = 'D:\tabtv\tmp'
$env:TMP  = 'D:\tabtv\tmp'
New-Item -ItemType Directory -Force $env:TEMP | Out-Null

function Step($name, [scriptblock]$body) {
    Write-Host "→ $name"
    & $body
    if ($LASTEXITCODE -ne 0) { throw "$name 失败，退出码 $LASTEXITCODE" }
}

Push-Location (Join-Path $root 'backend')
try { Step '错误码 → Go + TS' { go run ./tools/codegen } } finally { Pop-Location }

Push-Location (Join-Path $root 'api')
try { Step 'OpenAPI → Go 类型与 server 接口' { go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.8.0 -config oapi-codegen.yaml openapi.yaml } } finally { Pop-Location }

Push-Location $root
try { Step 'OpenAPI → TypeScript 类型' { pnpm exec openapi-typescript api/openapi.yaml -o packages/api-client/src/generated/api.ts } } finally { Pop-Location }

Push-Location (Join-Path $root 'backend')
try { Step 'gofmt transport' { gofmt -w ./internal/transport } } finally { Pop-Location }

Write-Host '✅ 生成完成'
