import { createHash } from 'node:crypto';
import { createReadStream, existsSync } from 'node:fs';
import { cp, mkdir, mkdtemp, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const desktopDir = path.join(root, 'desktop');
const mygoConfig = JSON.parse(await readFile(path.join(desktopDir, 'mygo.json'), 'utf8'));
const args = process.argv.slice(2);
const version = (args.find((argument) => /^v?\d+\.\d+\.\d+/.test(argument)) ?? mygoConfig.version).replace(/^v/, '');
if (!/^\d+\.\d+\.\d+(-[a-zA-Z0-9.-]+)?$/.test(version)) throw new Error('Invalid release version');

const platformFlagIndex = args.indexOf('--platform');
const defaultArch = process.arch === 'x64' ? 'amd64' : process.arch;
const defaultOS = process.platform === 'win32' ? 'windows' : process.platform;
const rawPlatform = platformFlagIndex >= 0 ? args[platformFlagIndex + 1] : `${defaultOS}/${defaultArch}`;
if (!rawPlatform) throw new Error('Missing value for --platform');
const targets = rawPlatform.split(',').map((entry) => entry.trim()).filter(Boolean);
const skipDmg = args.includes('--skip-dmg');
const output = path.join(root, 'bin/release');
await mkdir(output, { recursive: true });

function execute(command, arguments_, cwd = root) {
  const result = spawnSync(command, arguments_, { cwd, stdio: 'inherit', env: process.env });
  if (result.status !== 0) throw new Error(`${command} failed (${result.status ?? result.error?.message})`);
}

async function sha256File(filePath) {
  const digest = createHash('sha256');
  for await (const chunk of createReadStream(filePath)) digest.update(chunk);
  return digest.digest('hex');
}

function zipDirectory(sourceParentDir, folderName, destinationZip) {
  if (process.platform === 'win32') {
    execute('tar', ['-a', '-cf', destinationZip, '-C', sourceParentDir, folderName]);
  } else {
    execute('zip', ['-qr', destinationZip, folderName], sourceParentDir);
  }
}

const stageRoot = await mkdtemp(path.join(tmpdir(), 'axiomdam-desktop-release-'));
const buildOut = path.join(stageRoot, 'build');
const licensesDir = path.join(stageRoot, 'licenses-go');
const artifacts = [];

try {
  execute('go', ['run', 'github.com/google/go-licenses/v2@v2.0.1', 'save', '.', `--save_path=${licensesDir}`, '--ignore=github.com/axiomdam/axiomdam', '--ignore=github.com/timzifer/cera/internal/stdfont', '--force'], desktopDir);
  const ceraModule = spawnSync('go', ['list', '-m', '-f', '{{.Dir}}', 'github.com/timzifer/cera'], { cwd: desktopDir, encoding: 'utf8' });
  if (ceraModule.status !== 0 || !ceraModule.stdout.trim()) throw new Error('Could not locate the Cera module for its bundled font licenses');
  const ceraFontLicenseSource = path.join(ceraModule.stdout.trim(), 'internal/stdfont');
  const ceraFontLicenseDestination = path.join(licensesDir, 'cera-standard-fonts');
  await mkdir(ceraFontLicenseDestination, { recursive: true });
  for (const filename of ['LICENSE-DejaVu', 'LICENSE-TeXGyre']) {
    await cp(path.join(ceraFontLicenseSource, filename), path.join(ceraFontLicenseDestination, filename));
  }

  const mygoArgs = ['tool', 'mygo', 'build', '-version', `v${version}`, '-platform', targets.join(','), '-skip-installer', '-o', buildOut];
  if (skipDmg) mygoArgs.push('-skip-dmg');
  execute('go', mygoArgs, desktopDir);

  const noticeFiles = ['LICENSE', 'TRADEMARK.md', 'THIRD_PARTY_NOTICES.md', 'SECURITY.md', 'CHANGELOG.md'];

  for (const target of targets) {
    const [system, arch] = target.split('/');
    const targetDir = path.join(buildOut, `${system}-${arch}`);
    if (!existsSync(targetDir)) throw new Error(`Expected desktop build output at ${targetDir}`);

    if (system === 'darwin') {
      const dmgCandidates = [`axiomdam-${version}.dmg`, `axiomdam-${version}-${arch}.dmg`];
      const dmgSource = dmgCandidates.map((file) => path.join(targetDir, file)).find((file) => existsSync(file));
      if (dmgSource) {
        const dest = path.join(output, `axiomdam-desktop_${version}_darwin_${arch}.dmg`);
        await cp(dmgSource, dest);
        artifacts.push(dest);
      } else {
        const appBundle = path.join(targetDir, 'AxiomDAM.app');
        if (!existsSync(appBundle)) throw new Error(`Neither DMG nor AxiomDAM.app found in ${targetDir}`);
        const zipStage = path.join(stageRoot, `stage-darwin-${arch}`);
        const bundleRoot = path.join(zipStage, `axiomdam-desktop_${version}_darwin_${arch}`);
        await mkdir(bundleRoot, { recursive: true });
        await cp(appBundle, path.join(bundleRoot, 'AxiomDAM.app'), { recursive: true });
        for (const filename of noticeFiles) await cp(path.join(root, filename), path.join(bundleRoot, filename));
        await cp(licensesDir, path.join(bundleRoot, 'licenses/go'), { recursive: true });
        const dest = path.join(output, `axiomdam-desktop_${version}_darwin_${arch}.zip`);
        zipDirectory(zipStage, `axiomdam-desktop_${version}_darwin_${arch}`, dest);
        artifacts.push(dest);
      }
    } else if (system === 'linux') {
      const entries = await readdir(targetDir);
      const deb = entries.find((file) => file.endsWith('.deb'));
      const rpm = entries.find((file) => file.endsWith('.rpm'));
      const tar = entries.find((file) => file.endsWith('.tar.gz'));
      if (tar) {
        const dest = path.join(output, `axiomdam-desktop_${version}_linux_${arch}.tar.gz`);
        await cp(path.join(targetDir, tar), dest);
        artifacts.push(dest);
      }
      if (deb) {
        const dest = path.join(output, `axiomdam-desktop_${version}_linux_${arch}.deb`);
        await cp(path.join(targetDir, deb), dest);
        artifacts.push(dest);
      }
      if (rpm) {
        const dest = path.join(output, `axiomdam-desktop_${version}_linux_${arch}.rpm`);
        await cp(path.join(targetDir, rpm), dest);
        artifacts.push(dest);
      }
    } else if (system === 'windows') {
      const folderName = `axiomdam-desktop_${version}_windows_${arch}`;
      const zipStage = path.join(stageRoot, `stage-windows-${arch}`);
      const bundleRoot = path.join(zipStage, folderName);
      await mkdir(bundleRoot, { recursive: true });
      await cp(path.join(targetDir, 'AxiomDAM.exe'), path.join(bundleRoot, 'AxiomDAM.exe'));
      if (existsSync(path.join(targetDir, 'icon.png'))) {
        await cp(path.join(targetDir, 'icon.png'), path.join(bundleRoot, 'icon.png'));
      }
      await cp(path.join(desktopDir, 'README.md'), path.join(bundleRoot, 'README.md'));
      for (const filename of noticeFiles) await cp(path.join(root, filename), path.join(bundleRoot, filename));
      await cp(licensesDir, path.join(bundleRoot, 'licenses/go'), { recursive: true });
      const dest = path.join(output, `${folderName}.zip`);
      zipDirectory(zipStage, folderName, dest);
      artifacts.push(dest);
    } else {
      throw new Error(`Unsupported desktop release target: ${target}`);
    }
  }

  const lines = [];
  for (const artifact of artifacts.sort()) {
    lines.push(`${await sha256File(artifact)}  ${path.basename(artifact)}`);
    console.log(`Packaged ${path.basename(artifact)}`);
  }
  await writeFile(path.join(output, 'SHA256SUMS.desktop'), lines.join('\n') + '\n');
  console.log(`Desktop release artifacts: ${output}`);
} finally {
  await rm(stageRoot, { recursive: true, force: true });
}
