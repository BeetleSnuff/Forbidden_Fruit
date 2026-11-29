import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, '..');

describe('Bugfix regressions', () => {
    it('offline.html encodes # and ? in local file URLs', () => {
        const html = fs.readFileSync(path.join(root, 'offline.html'), 'utf8');
        assert.match(html, /encodeURI\(t\.path\)\.replace\(\/#\/g,\s*'%23'\)\.replace\(\/\\\?\/g,\s*'%3F'\)/);
    });

    it('preload onUpdateStatus returns an unsubscribe function', () => {
        const preload = fs.readFileSync(path.join(root, 'preload.cjs'), 'utf8');
        assert.match(preload, /onUpdateStatus:\s*\(cb\)\s*=>\s*\{[\s\S]*?removeListener\('updater:status',\s*listener\)[\s\S]*?\}/);
    });

    it('engine-playback fixes Hi-Res Lossless label and update status cleanup/errors', () => {
        const src = fs.readFileSync(path.join(root, 'src', 'engine-playback.js'), 'utf8');
        assert.match(src, /hiRes\s*\?\s*'Hi-Res Lossless'\s*:\s*'Lossless'/);
        assert.match(src, /dlg\._unsubUpdateStatus/);
        assert.match(src, /st\?\.status === 'error'/);
        assert.match(src, /\(st\?\.isDev && st\?\.hasUpdate\)/);
    });

    it('main.mjs updater dedupes concurrent checks, checks file existence, uses positional shell args, and quits cleanly', () => {
        const main = fs.readFileSync(path.join(root, 'main.mjs'), 'utf8');
        assert.match(main, /let _updateCheckPromise = null;/);
        assert.match(main, /existsSync\(updatePath\)/);
        assert.match(main, /spawn\('bash',\s*\['-c',\s*script,\s*'_',\s*String\(process\.pid\),\s*updatePath,\s*process\.execPath\]/);
        const applyBlock = main.slice(main.indexOf('async function applyUpdate()'), main.indexOf('const url = _updaterState.info?.releaseUrl'));
        assert.doesNotMatch(applyBlock, /app\.exit\(/);
        assert.match(applyBlock, /app\.quit\(\)/);
    });
});
