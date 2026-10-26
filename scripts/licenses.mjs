import { cp, mkdir, readFile, readdir, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const web = path.join(root, 'web');
const destination = path.resolve(process.argv[2] ?? path.join(root, 'bin/licenses/npm'));
const lock = JSON.parse(await readFile(path.join(web, 'package-lock.json'), 'utf8'));
const notices = [];
await mkdir(destination, { recursive: true });

for (const [relative, entry] of Object.entries(lock.packages)) {
  if (!relative || entry.dev) continue;
  const directory = path.join(web, relative);
  const metadata = JSON.parse(await readFile(path.join(directory, 'package.json'), 'utf8'));
  const name = `${metadata.name}@${metadata.version}`;
  const files = (await readdir(directory)).filter((filename) => /^(licen[cs]e|copying|ofl|notice)(\.|$)/i.test(filename));
  if (!files.length) throw new Error(`Missing license text for ${name}`);
  const target = path.join(destination, name.replace(/[^a-zA-Z0-9_.-]/g, '_'));
  await mkdir(target, { recursive: true });
  for (const filename of files) await cp(path.join(directory, filename), path.join(target, filename), { recursive: true });
  notices.push({ name: metadata.name, version: metadata.version, license: metadata.license, files });
}

notices.sort((left, right) => left.name.localeCompare(right.name));
await writeFile(path.join(destination, 'manifest.json'), JSON.stringify(notices, null, 2) + '\n');
console.log(`Collected license texts for ${notices.length} production npm packages`);