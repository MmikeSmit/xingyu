import { readdir, readFile, writeFile, mkdir, rm, copyFile } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import JavaScriptObfuscator from 'javascript-obfuscator'
import * as esbuild from 'esbuild'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const frontendDir = path.resolve(__dirname, '..')
const rootDir = path.resolve(frontendDir, '..')
const cdkAssetsDir = path.join(frontendDir, 'dist', 'assets')
const storeSrcDir = path.join(rootDir, 'storefront', 'public')
const storeDistDir = path.join(rootDir, 'storefront', 'public-dist')

const obfuscatorOptions = {
  compact: true,
  controlFlowFlattening: false, // Keep false to preserve fast mobile rendering & ESM bindings
  deadCodeInjection: false,
  identifierNamesGenerator: 'hexadecimal',
  numbersToExpressions: true,
  renameGlobals: false,
  selfDefending: false,
  simplify: true,
  splitStrings: true,
  splitStringsChunkLength: 7,
  stringArray: true,
  stringArrayCallsTransform: true,
  stringArrayCallsTransformThreshold: 1,
  stringArrayEncoding: ['rc4'],
  stringArrayIndexShift: true,
  stringArrayRotate: true,
  stringArrayShuffle: true,
  stringArrayWrappersCount: 2,
  stringArrayWrappersChainedCalls: true,
  stringArrayWrappersParametersMaxCount: 4,
  stringArrayWrappersType: 'function',
  stringArrayThreshold: 1,
  transformObjectKeys: false,
  unicodeEscapeSequence: false,
}

async function obfuscateCdkFrontend() {
  const files = await readdir(cdkAssetsDir)
  let count = 0
  for (const f of files) {
    // Obfuscate all app chunks (s-*.js), skip vendor Vue runtime (v-*.js)
    if (!f.endsWith('.js') || f.startsWith('v-')) continue
    const fullPath = path.join(cdkAssetsDir, f)
    const code = await readFile(fullPath, 'utf8')
    const result = JavaScriptObfuscator.obfuscate(code, {
      ...obfuscatorOptions,
      target: 'browser-no-eval',
    })
    await writeFile(fullPath, result.getObfuscatedCode(), 'utf8')
    count++
  }
  console.log(`[obfuscate] Encrypted & obfuscated ${count} CDK SPA chunks in dist/assets`)
}

async function buildObfuscatedStorefront() {
  await rm(storeDistDir, { recursive: true, force: true })
  await mkdir(storeDistDir, { recursive: true })

  // 1. Bundle app.js + cloud-ui.js into single minified ESM via esbuild (keeping ./qr.js as pre-minified external math module)
  const bundled = await esbuild.build({
    entryPoints: [path.join(storeSrcDir, 'app.js')],
    bundle: true,
    external: ['./qr.js'],
    format: 'esm',
    minify: true,
    write: false,
    target: ['es2020'],
  })
  const rawBundle = bundled.outputFiles[0].text
  const obfStore = JavaScriptObfuscator.obfuscate(rawBundle, {
    ...obfuscatorOptions,
    target: 'browser-no-eval',
  })
  await writeFile(path.join(storeDistDir, 'app.js'), obfStore.getObfuscatedCode(), 'utf8')
  // Empty decoy module for /cloud-ui.js (already bundled inside app.js!)
  await writeFile(path.join(storeDistDir, 'cloud-ui.js'), 'export{};\n', 'utf8')

  // 2. Minify style.css via esbuild
  const rawCss = await readFile(path.join(storeSrcDir, 'style.css'), 'utf8')
  const minCss = await esbuild.transform(rawCss, { loader: 'css', minify: true })
  await writeFile(path.join(storeDistDir, 'style.css'), minCss.code, 'utf8')

  // 3. Compact index.html (strip comments & collapse whitespace)
  const rawHtml = await readFile(path.join(storeSrcDir, 'index.html'), 'utf8')
  const minHtml = rawHtml
    .replace(/<!--[\s\S]*?-->/g, '')
    .replace(/>\s+</g, '><')
    .trim()
  await writeFile(path.join(storeDistDir, 'index.html'), minHtml, 'utf8')

  // 4. Copy only public static icons/images + pre-minified qr.js (NEVER copy admin.html / admin.js / admin.css!)
  for (const asset of ['qr.js', 'logo.svg', 'openai.svg', 'grok.svg', 'claude.svg', 'gemini.svg', 'sky.png']) {
    await copyFile(path.join(storeSrcDir, asset), path.join(storeDistDir, asset))
  }
  console.log(`[obfuscate] Built encrypted storefront bundle in storefront/public-dist`)
}

await obfuscateCdkFrontend()
await buildObfuscatedStorefront()
