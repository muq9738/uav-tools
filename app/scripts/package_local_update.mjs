// Package the files from a verified local installation for the MyGo updater.
// Usage: node app/scripts/package_local_update.mjs <platform> <package> [output-directory]
import { createHash, createPrivateKey, createPublicKey, sign } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { createReadStream } from 'node:fs'
import { mkdir, mkdtemp, readFile, rename, rm, stat, writeFile } from 'node:fs/promises'
import { homedir } from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const app = fileURLToPath(new URL('../', import.meta.url))
const { MYGO_UPDATER_PRIVATE_KEY: providedKey, ...toolEnv } = process.env

async function signingKey(publicKey) {
  const file = toolEnv.MYGO_UPDATER_PRIVATE_KEY_FILE || path.join(homedir(), 'Library/Application Support/mygo/update-keys/mygo-update.key')
  const raw = Buffer.from((providedKey || await readFile(file, 'utf8')).trim(), 'base64')
  if (raw.length !== 64) throw new Error('Expected a MyGo Ed25519 private key')
  // MyGo stores the 32-byte seed followed by the public key. Node imports the seed as PKCS#8.
  const prefix = Buffer.from('302e020100300506032b657004220420', 'hex')
  const key = createPrivateKey({ key: Buffer.concat([prefix, raw.subarray(0, 32)]), type: 'pkcs8', format: 'der' })
  const derived = createPublicKey(key).export({ type: 'spki', format: 'der' }).subarray(-32)
  if (!derived.equals(raw.subarray(32)) || derived.toString('base64') !== publicKey) {
    throw new Error('The signing key does not match updates.publicKey')
  }
  return key
}

async function packageUpdate(platform, directory, output) {
  if (!directory || !['windows-amd64', 'darwin-arm64'].includes(platform)) {
    throw new Error('Usage: package_local_update.mjs <windows-amd64|darwin-arm64> <package> [output-directory]')
  }
  const config = JSON.parse(await readFile(path.join(app, 'mygo.json'), 'utf8'))
  const { name, slug, version, updates } = config
  const source = path.resolve(directory)
  const out = path.resolve(output || path.join(app, 'dist', `v${version}`))
  if (out === source || out.startsWith(source + path.sep)) throw new Error('Place the output directory outside the package')
  const mac = platform === 'darwin-arm64'
  const resources = mac ? path.join(source, 'Contents/Resources') : source
  const runtime = JSON.parse(await readFile(path.join(resources, 'bin/native-runtime.json'), 'utf8'))
  if (runtime.platform !== platform || runtime.capabilities.version !== version) throw new Error('Native runtime platform or version mismatch')
  execFileSync('python3', [path.join(app, 'scripts/build.py'), '--verify-package', source], { stdio: 'inherit', env: toolEnv })

  let entries
  if (mac) {
    const bundleVersion = execFileSync('plutil', ['-extract', 'CFBundleShortVersionString', 'raw', '-o', '-', path.join(source, 'Contents/Info.plist')], { encoding: 'utf8', env: toolEnv }).trim()
    if (bundleVersion !== version || path.basename(source) !== `${name}.app`) throw new Error('App bundle name or version mismatch')
    entries = [path.basename(source)]
  } else {
    entries = (await readFile(path.join(source, '.mygo-files'), 'utf8')).trimEnd().split(/\r?\n/)
    if (!entries.includes(`${name}.exe`) || !entries.includes('bin') || entries.some(n => !n || ['.', '..', '.mygo-files'].includes(n) || /[/\\\0]/.test(n))) {
      throw new Error('Invalid Windows installation file list')
    }
    entries.push('.mygo-files')
  }

  const changelog = await readFile(path.join(app, updates.changelog || 'CHANGELOG.md'), 'utf8')
  const sections = changelog.split(/^## /m).slice(1)
  const section = sections.find(text => text.split('\n', 1)[0].trim() === version)
  if (!section) throw new Error(`No changelog section for ${version}`)
  const key = await signingKey(updates.publicKey)
  await mkdir(out, { recursive: true })
  const scratch = await mkdtemp(path.join(out, '.local-update-'))
  const filename = `${slug}-${version}-${platform}.tar.gz`
  const manifestName = `update-${platform}.json`
  const archive = path.join(scratch, filename)
  try {
    execFileSync('tar', ['-czf', archive, '-C', mac ? path.dirname(source) : source, '--', ...entries], { env: { ...toolEnv, COPYFILE_DISABLE: '1' } })
    const hash = createHash('sha256')
    for await (const chunk of createReadStream(archive)) hash.update(chunk)
    const manifest = {
      version, notes: section.slice(section.indexOf('\n') + 1).trim(), date: new Date().toISOString(),
      url: `https://github.com/${updates.github}/releases/download/v${version}/${filename}`,
      size: (await stat(archive)).size, signature: sign(null, hash.digest(), key).toString('base64'),
    }
    await writeFile(path.join(scratch, manifestName), JSON.stringify(manifest, null, 2) + '\n')
    await rename(archive, path.join(out, filename))
    await rename(path.join(scratch, manifestName), path.join(out, manifestName))
    console.log(`Signed ${filename} (${manifest.size} bytes) and wrote ${manifestName}`)
  } finally {
    await rm(scratch, { recursive: true, force: true })
  }
}

packageUpdate(...process.argv.slice(2)).catch(error => { console.error(error.message); process.exitCode = 1 })
