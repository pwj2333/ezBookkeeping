// Run against a built instance: CHROME_BIN=/path/to/chrome node check-browser-startup.mjs http://127.0.0.1:8080
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import http from 'node:http';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';

const upstream = new URL(process.argv[2] || 'http://127.0.0.1:8080');
const browser = process.env.CHROME_BIN || 'google-chrome';
const profileRoot = await mkdtemp(join(tmpdir(), 'ezbookkeeping-browser-check-'));
// Capture uncaught exceptions before the production modules start, without changing production files.
const observer = `<script>window.addEventListener('error',e=>{document.documentElement.dataset.startupError=e.message});window.addEventListener('unhandledrejection',e=>{document.documentElement.dataset.startupError=String(e.reason)})</script>`;
const proxy = http.createServer(async (req, res) => {
    try {
        const url = new URL(req.url, 'http://localhost');
        const result = await fetch(new URL(url.pathname + url.search, upstream), { signal: AbortSignal.timeout(15000) });
        const type = result.headers.get('content-type') || '';
        const headers = { 'content-type': type, 'cache-control': 'no-store' };
        if (type.includes('text/html')) {
            res.writeHead(result.status, headers).end((await result.text()).replace('<head>', '<head>' + observer));
        } else {
            res.writeHead(result.status, headers).end(Buffer.from(await result.arrayBuffer()));
        }
    } catch (error) {
        res.writeHead(502).end(String(error));
    }
});

try {
    await new Promise(resolve => proxy.listen(0, '127.0.0.1', resolve));
    for (const page of ['desktop', 'mobile']) {
        const address = `http://127.0.0.1:${proxy.address().port}/${page}#/`;
        const args = ['--headless', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
            '--disable-extensions', '--disable-background-networking', '--disable-dev-shm-usage',
            '--virtual-time-budget=12000', '--timeout=30000', '--dump-dom',
            `--user-data-dir=${join(profileRoot, page)}`, address];
        const output = await new Promise((resolve, reject) => {
            const child = spawn(browser, args, { windowsHide: true });
            let stdout = '', stderr = '';
            const timer = setTimeout(() => { child.kill(); reject(new Error(`${page}: browser timed out`)); }, 45000);
            child.stdout.on('data', data => { stdout += data; });
            child.stderr.on('data', data => { stderr += data; });
            child.on('error', error => { clearTimeout(timer); reject(error); });
            child.on('close', code => {
                clearTimeout(timer);
                if (code !== 0) reject(new Error(`${page}: browser exited ${code}: ${stderr.slice(-2000)}`));
                else resolve(stdout);
            });
        });
        assert(!output.includes('data-startup-error='), `${page}: ${output.match(/data-startup-error="([^"]*)"/)?.[1]}`);
        assert(/<input\b[^>]*type="password"/.test(output), `${page}: login form did not render`);
        assert(/<button\b|<a\b[^>]*class="[^"]*button/.test(output), `${page}: login controls missing`);
        console.log(`${page}: production JavaScript executed and login form rendered without uncaught errors`);
    }
} finally {
    proxy.closeAllConnections();
    await new Promise(resolve => proxy.close(resolve));
    assert.equal(dirname(profileRoot), resolve(tmpdir()));
    await rm(profileRoot, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
