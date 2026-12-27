// Tests for static/js/app.js, run under node by TestAppJS (appjs_test.go).
//
// app.js is a browser script: one class and a DOMContentLoaded hook. It is
// loaded into a vm context with just enough of a DOM, and the class is used
// through its prototype so the constructor (which builds the page) never runs.
'use strict';

const assert = require('assert');
const fs = require('fs');
const vm = require('vm');

const source = fs.readFileSync(process.argv[2], 'utf8');

const tests = [];
const test = (name, fn) => tests.push({ name, fn });

// A tile element as updatePanelTile touches it.
function tileElement() {
    return {
        dataset: { waiting: '1' },
        textContent: '',
        innerHTML: '',
        querySelectorAll: () => [],
    };
}

// An app instance built without its constructor, from a document whose
// getElementById answers with the given element. globals replace those of the
// browser it is given by default.
function loadWithElement(element, globals = {}) {
    const context = {
        console: { log() {}, warn() {}, error() {} },
        document: { addEventListener() {}, getElementById: () => element },
        window: {},
        WebSocket: { OPEN: 1 },
        setTimeout, clearTimeout,
        ...globals,
    };
    vm.createContext(context);
    vm.runInContext(source, context, { filename: 'app.js' });
    const App = vm.runInContext('MonitoringApp', context);
    const app = Object.create(App.prototype);
    app.clearStatusNoData = () => {};
    app.markClippedReadings = () => {};
    app.escapeHtml = s => String(s);
    app.escapeAttr = s => String(s);
    return app;
}

function rowNames(html) {
    return [...html.matchAll(/<span class="panel-row-name">([^<]*)<\/span>/g)].map(m => m[1]);
}

test('multi-reading info metric on an indexed panel keeps the row identity in its names', () => {
    const element = tileElement();
    const app = loadWithElement(element);
    const panel = {
        type: 'text',
        title: 'Entity info',
        metric: 'snmp_entity_info',
        index_labels: ['ent_index'],
        series_labels: ['ent_name'],
    };
    const metrics = [
        { metric: { ent_index: '1', ent_name: 'Fan1', model: 'F-100', serial: 'A1' }, value: 1 },
        { metric: { ent_index: '2', ent_name: 'Fan2', model: 'F-100', serial: 'B2' }, value: 1 },
    ];
    app.updatePanelTile({ panel, elementId: 'x' }, metrics);

    const names = rowNames(element.innerHTML);
    assert.deepStrictEqual(names, [
        'Fan1 ent_name', 'Fan1 model', 'Fan1 serial',
        'Fan2 ent_name', 'Fan2 model', 'Fan2 serial',
    ]);
});

test('multi-reading info metric on an unindexed panel keeps the bare label', () => {
    const element = tileElement();
    const app = loadWithElement(element);
    const panel = { type: 'text', title: 'System', metric: 'snmp_system_info', index_labels: [] };
    app.updatePanelTile({ panel, elementId: 'x' }, [
        { metric: { sys_name: 'sw1', sys_descr: 'Switch' }, value: 1 },
    ]);
    assert.deepStrictEqual(rowNames(element.innerHTML), ['sys_descr', 'sys_name']);
});

// A render that throws part way through subscribeToPanels must not
// leave a subscription recorded that was never sent.
function subscribeApp(sent) {
    const app = loadWithElement(null);
    app.activeSubscriptions = new Map();
    app.ws = { readyState: 1, send: m => sent.push(JSON.parse(m)) };
    app.WS_OPEN = 1;
    app.panelElementId = (d, m, p) => `${d}-${m}-${p.query}`;
    app.backfillPanel = () => Promise.resolve();
    return app;
}

test('a panel that throws while subscribing leaves no subscription recorded', () => {
    const sent = [];
    const app = subscribeApp(sent);
    app.initializeEmptyChart = (id) => {
        if (id.endsWith('bad')) throw new Error('chart will not initialise');
    };
    const panels = [
        { type: 'gauge', query: 'good', metric: 'm1' },
        { type: 'gauge', query: 'bad', metric: 'm2' },
    ];
    assert.throws(() => app.subscribeToPanels('dev', 'MIB', panels), /initialise/);
    assert.strictEqual(app.activeSubscriptions.has('dev-MIB'), false);
    assert.strictEqual(sent.length, 0);
});

test('a successful subscribeToPanels records and sends the subscription', () => {
    const sent = [];
    const app = subscribeApp(sent);
    app.initializeEmptyChart = () => {};
    app.subscribeToPanels('dev', 'MIB', [{ type: 'gauge', query: 'q1', metric: 'm1' }]);
    assert.strictEqual(app.activeSubscriptions.has('dev-MIB'), true);
    assert.deepStrictEqual(sent.map(m => m.queries), [['q1']]);
});

// The device form as the app touches it: fields by name, and the elements it
// finds by id. A select takes only a value it has an option for, as in a browser.
function deviceForm() {
    const select = (...values) => {
        let current = values[0];
        const options = values.map(value => ({ value }));
        return {
            options,
            appendChild(option) { options.push(option); },
            get value() { return current; },
            set value(v) { current = options.some(o => o.value === v) ? v : ''; },
        };
    };
    const fields = { community: { value: 'public' } };
    for (const name of ['id', 'name', 'address', 'port', 'enabled', 'username', 'auth_password', 'priv_password']) {
        fields[name] = { value: '' };
    }
    fields.snmp_version = select('v2c', 'v1', 'v3');
    fields.auth_protocol = select('SHA', 'MD5', '');
    fields.priv_protocol = select('AES', 'DES', '');
    return {
        fields,
        reset() { fields.community.value = 'public'; },
        querySelector: selector => fields[/name="([^"]+)"/.exec(selector)[1]],
    };
}

// An app on that form whose server answers every request with one response.
function deviceApp(response) {
    const form = deviceForm();
    const elements = { deviceForm: form };
    const requests = [];
    const notices = [];
    const app = loadWithElement(null, {
        document: {
            addEventListener() {},
            createElement: () => ({}),
            getElementById: id => (elements[id] ||= { textContent: '', innerHTML: '', hidden: false }),
            querySelector: form.querySelector,
        },
        fetch: async (url, options) => {
            requests.push(options);
            return response;
        },
    });
    app.showModal = () => {};
    app.closeModal = () => {};
    app.loadStoredDevices = async () => {};
    app.showNotification = message => notices.push(message);
    return { app, form, elements, requests, notices };
}

const formData = values => ({ get: name => values[name] ?? null });

test('the device page states whether a credential is set, not its value', () => {
    const { app, elements } = deviceApp();
    app.renderDeviceInfo({ name: 'a', address: 'b', snmp_version: 'v2c', community_set: true });
    assert.match(elements.deviceInfo.innerHTML, /Community:<\/label>\s*<span>Set</);
    app.renderDeviceInfo({ name: 'a', address: 'b', snmp_version: 'v2c', community_set: false });
    assert.match(elements.deviceInfo.innerHTML, /Community:<\/label>\s*<span>Not set</);

    app.renderDeviceInfo({ name: 'a', address: 'b', snmp_version: 'v3', auth_password_set: true });
    assert.match(elements.deviceInfo.innerHTML, /Authentication password:<\/label>\s*<span>Set</);
    assert.match(elements.deviceInfo.innerHTML, /Privacy password:<\/label>\s*<span>Not set</);
    assert.doesNotMatch(elements.deviceInfo.innerHTML, /Community/);
});

test('the edit form opens with an empty community that may stay empty', async () => {
    const device = { id: 4, name: 'a', address: 'b', snmp_version: 'v2c', port: 161, community_set: true };
    const { app, form } = deviceApp({ ok: true, json: async () => device });
    await app.showEditDeviceModal(4);
    assert.strictEqual(form.fields.community.value, '');
    assert.strictEqual(form.fields.community.required, false);

    // A device without one, and a new device, must be given one.
    device.community_set = false;
    await app.showEditDeviceModal(4);
    assert.strictEqual(form.fields.community.required, true);
    device.community_set = true;
    await app.showEditDeviceModal(4);
    app.showAddDeviceModal();
    assert.strictEqual(form.fields.community.value, 'public');
    assert.strictEqual(form.fields.community.required, true);
});

// The server drops a passphrase whose protocol is gone, so the form must not
// change a protocol by being opened and saved.
test('the edit form keeps the protocols of a v3 device', async () => {
    const device = { id: 4, name: 'a', address: 'b', snmp_version: 'v3', auth_protocol: 'SHA256' };
    const { app, form } = deviceApp({ ok: true, json: async () => device });
    await app.showEditDeviceModal(4);
    assert.strictEqual(form.fields.auth_protocol.value, 'SHA256');
    assert.strictEqual(form.fields.priv_protocol.value, '');
});

test('saving a device sends only the community that was typed', async () => {
    const { app, requests } = deviceApp({ ok: true });
    const values = { id: '4', name: 'a', address: 'b', snmp_version: 'v2c', port: '161', community: '' };
    await app.saveDevice(formData(values));
    await app.saveDevice(formData({ ...values, community: 'typed' }));
    const [blank, typed] = requests.map(r => JSON.parse(r.body));
    assert.strictEqual('community' in blank, false);
    assert.strictEqual(typed.community, 'typed');
});

test('a refused save shows the reason the server gave', async () => {
    const { app, notices } = deviceApp({ ok: false, status: 400, text: async () => 'credentials missing\n' });
    await app.saveDevice(formData({ id: '4', name: 'a', address: 'b', snmp_version: 'v2c', port: '161' }));
    assert.deepStrictEqual(notices, ['Failed to update device: credentials missing']);
});

(async () => {
    let failed = 0;
    for (const { name, fn } of tests) {
        try {
            await fn();
            console.log(`ok   ${name}`);
        } catch (error) {
            failed++;
            console.log(`FAIL ${name}\n${error.stack}`);
        }
    }
    process.exit(failed ? 1 : 0);
})();
