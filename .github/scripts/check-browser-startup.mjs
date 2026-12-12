// Run against a built instance: CHROME_BIN=/path/to/chrome node check-browser-startup.mjs http://127.0.0.1:8080
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { spawn } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import http from 'node:http';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';

const upstream = new URL(process.argv[2] || 'http://127.0.0.1:8080');
const browser = process.env.CHROME_BIN || 'google-chrome';
const profileRoot = await mkdtemp(join(tmpdir(), 'ezbookkeeping-browser-check-'));
let seed = null;
let apiResponses = [];
// Capture uncaught exceptions before the production modules start, without changing production files.
function observer() {
    return `<script>if(!sessionStorage.getItem('__sessionSeeded')){sessionStorage.setItem('__sessionSeeded','1');const seed=${JSON.stringify(seed).replaceAll('<', '\\u003c')};if(seed){localStorage.setItem('ebk_user_token',seed.token);if(seed.user)localStorage.setItem('ebk_user_info',JSON.stringify(seed.user))}}setInterval(()=>{if(!localStorage.getItem('ebk_user_token'))document.documentElement.dataset.staleTokenCleared='true'},50);window.addEventListener('error',e=>{document.documentElement.dataset.startupError=e.message});window.addEventListener('unhandledrejection',e=>{document.documentElement.dataset.startupError=String(e.reason)})</script>`;
}
const proxy = http.createServer(async (req, res) => {
    try {
        const url = new URL(req.url, 'http://localhost');
        const requestHeaders = {};
        for (const key of ['authorization', 'content-type', 'accept-language', 'x-timezone-name', 'x-timezone-offset']) {
            if (req.headers[key]) requestHeaders[key] = req.headers[key];
        }
        const chunks = [];
        for await (const chunk of req) chunks.push(chunk);
        const result = await fetch(new URL(url.pathname + url.search, upstream), {
            method: req.method, headers: requestHeaders,
            body: chunks.length ? Buffer.concat(chunks) : undefined, signal: AbortSignal.timeout(15000)
        });
        if (url.pathname.startsWith('/api/')) apiResponses.push({ path: url.pathname, status: result.status });
        const type = result.headers.get('content-type') || '';
        const headers = { 'content-type': type, 'cache-control': 'no-store' };
        if (type.includes('text/html')) {
            const body = (await result.text()).replace('<head>', '<head>' + observer());
            res.writeHead(result.status, headers).end(body);
        } else {
            const body = Buffer.from(await result.arrayBuffer());
            res.writeHead(result.status, headers).end(body);
        }
    } catch (error) {
        if (!res.headersSent) res.writeHead(502).end(String(error));
        else res.destroy();
    }
});

try {
    await new Promise(resolve => proxy.listen(0, '127.0.0.1', resolve));
    const cases = ['guest', 'stale'];
    let account;
    if (process.env.CHECK_AUTHENTICATED === '1') {
        assert(['127.0.0.1', 'localhost', '[::1]'].includes(upstream.hostname), 'Synthetic registration is limited to a local test instance');
        const username = 'browser_' + randomUUID().replaceAll('-', '').slice(0, 16);
        account = { username, password: randomUUID(), email: username + '@example.invalid', nickname: 'Browser Check', language: 'en', defaultCurrency: 'CNY', firstDayOfWeek: 1, categories: [] };
        const registration = await fetch(new URL('/api/register.json', upstream), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(account) });
        assert.equal((await registration.json()).success, true, 'Synthetic registration failed');
        cases.push('authenticated', 'assistant');
    }
    for (const scenario of cases) for (const page of ['desktop', 'mobile']) {
        seed = scenario === 'stale' ? { token: 'ebk-tk-from-old-deployment' } : null;
        if (scenario === 'authenticated' || scenario === 'assistant') {
            const login = await fetch(new URL('/api/authorize.json', upstream), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ loginName: account.username, password: account.password }) });
            const response = await login.json();
            assert.equal(response.success, true, 'Synthetic login failed');
            seed = response.result;
        }
        apiResponses = [];
        const route = scenario === 'assistant' ? (page === 'desktop' ? '/settings/assistant' : '/assistant') : '/';
        const address = `http://127.0.0.1:${proxy.address().port}/${page}${page === 'mobile' ? '#!' : '#'}${route}`;
        const args = ['--headless', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
            '--disable-extensions', '--disable-background-networking', '--disable-dev-shm-usage',
            '--virtual-time-budget=12000', '--timeout=30000', '--dump-dom',
            `--user-data-dir=${join(profileRoot, scenario + '-' + page)}`, address];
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
        if (!seed || scenario === 'stale') {
            assert(output.includes('data-stale-token-cleared="true"'), `${page}: stale login token was not cleared`);
            assert(/<input\b[^>]*type="password"/.test(output), `${page}: login form did not render`);
            if (scenario === 'stale') assert(apiResponses.some(r => r.status === 401), `${page}: stale credential did not reach authentication`);
        } else {
            assert(!/<input\b[^>]*type="password"/.test(output), `${page}: valid login returned to login form`);
            assert.equal(apiResponses.filter(r => r.status >= 400).length, 0, `${page}: ${JSON.stringify(apiResponses)}`);
            const required = scenario === 'assistant' ? '/api/v1/assistant/status.json' : '/api/v1/accounts/list.json';
            assert(apiResponses.some(r => r.path === required && r.status === 200), `${page}: expected ${required}`);
            if (scenario === 'assistant') assert(output.includes('assistant-input'), `${page}: assistant composer missing`);
        }
        assert(/<button\b|<a\b[^>]*class="[^"]*button/.test(output), `${page}: login controls missing`);
        console.log(`${page} ${scenario}: production UI rendered, authentication and API checks passed`);
    }
} finally {
    proxy.closeAllConnections();
    await new Promise(resolve => proxy.close(resolve));
    assert.equal(dirname(profileRoot), resolve(tmpdir()));
    await rm(profileRoot, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
