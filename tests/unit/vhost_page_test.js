// Unit tests for src/html/js/hosts.js, the host list logic of the vhost page.
// Run by tests/unit/test_vhost_page.sh: node vhost_page_test.js <hosts.js>
'use strict';
const assert = require('assert');
const fs = require('fs');
const vm = require('vm');

// The page loads hosts.js as a classic script: its functions are globals.
const page = vm.createContext({ URL });
vm.runInContext(fs.readFileSync(process.argv[2], 'utf8'), page);

const host = (name, project, service) => ({
    name,
    url: `https://${name}:8443`,
    ...(project && { project }),
    ...(service && { service }),
});
// { group: [host names] }
const groupNames = hosts => Object.fromEntries(
    Object.entries(page.groupHosts(hosts)).map(([group, list]) => [group, Array.from(list, h => h.name)]));
// The action of a key; the default place is a row in the cards, one of five stops.
const key = (name, at) => {
    const action = page.keyAction(name, { inSearch: false, searching: false, view: 'cards', index: 0, count: 5, onHeading: false, ...at });
    return action && { ...action };
};
const icon = (...args) => page.getServiceIconClass(host(...args));

const tests = {
    'hosts of one domain are split by Compose project'() {
        assert.deepStrictEqual(groupNames([
            host('api-shop.dev.example', 'shop', 'api'),
            host('api-blog.dev.example', 'blog', 'api'),
            host('admin-shop.dev.example', 'shop', 'admin'),
        ]), {
            shop: ['api-shop.dev.example', 'admin-shop.dev.example'],
            blog: ['api-blog.dev.example'],
        });
    },
    'one project with several domains is one group'() {
        assert.deepStrictEqual(groupNames([host('shop.localhost', 'shop'), host('shop.test', 'shop')]),
            { shop: ['shop.localhost', 'shop.test'] });
    },
    'a host without a project keeps its base domain as the group'() {
        assert.deepStrictEqual(groupNames([
            host('api.app.localhost'), host('www.app.localhost'), host('solo.localhost'),
        ]), {
            'app.localhost': ['api.app.localhost', 'www.app.localhost'],
            'solo.localhost': ['solo.localhost'],
        });
    },
    'a project can have the name of an Object property'() {
        assert.deepStrictEqual(groupNames([host('a.localhost', 'constructor')]), { constructor: ['a.localhost'] });
    },
    'the first label of the host selects the icon'() {
        assert.strictEqual(icon('api.app.localhost'), 'icon-api');
        assert.strictEqual(icon('pgadmin.app.localhost'), 'icon-db');
        assert.strictEqual(icon('API.app.localhost'), 'icon-api');
    },
    'the first label of the host wins over the service'() {
        assert.strictEqual(icon('api.app.localhost', 'app', 'web'), 'icon-api');
    },
    'the Compose service selects the icon when the host label does not'() {
        assert.strictEqual(icon('api-shop.dev.example', 'shop', 'api'), 'icon-api');
        assert.strictEqual(icon('shop.localhost', 'shop', 'admin'), 'icon-admin');
    },
    'the first word of the host label selects the icon without a service'() {
        assert.strictEqual(icon('docs-shop.dev.example'), 'icon-docs');
        assert.strictEqual(icon('vite-admin-shop.dev.example', 'shop', 'admin-js'), 'icon-fe');
    },
    'the first word of the service is the last try'() {
        assert.strictEqual(icon('shop.localhost', 'shop', 'admin-js'), 'icon-admin');
        assert.strictEqual(icon('shop.localhost', 'shop', 'db_1'), 'icon-db');
    },
    'a project name inside the host does not select the icon'() {
        assert.strictEqual(icon('docling-api.dev.example', 'api', 'docling'), 'icon-default');
    },
    'the service name is the Compose service, else the first label of the host'() {
        assert.strictEqual(page.serviceName(host('vite-admin-shop.dev.example', 'shop', 'admin-js')), 'admin-js');
        assert.strictEqual(page.serviceName(host('mail.app.localhost')), 'mail');
    },
    'the host name is split where the repeated project part starts'() {
        const split = (...args) => Array.from(page.splitHostName(host(...args)));
        assert.deepStrictEqual(split('vite-admin-shop.dev.example', 'shop', 'admin-js'), ['vite-admin', '-shop.dev.example']);
        assert.deepStrictEqual(split('shop.dev.example', 'shop'), ['shop', '.dev.example']);
        assert.deepStrictEqual(split('api.app.localhost'), ['api', '.app.localhost']);
    },
    'a search needs every word, in the project, the service or the host name'() {
        const found = query => page.matchesSearch(host('vite-admin-shop.dev.example', 'shop', 'admin-js'), query);
        assert.strictEqual(found(''), true);
        assert.strictEqual(found('ADMIN-JS'), true);
        assert.strictEqual(found('  shop   vite '), true);
        assert.strictEqual(found('shop api'), false);
        assert.strictEqual(page.matchesSearch(host('api.localhost'), 'undefined'), false);
    },
    'the found text is marked, special characters are plain text'() {
        const parts = (text, query) => Array.from(page.markParts(text, query), p => [p.text, p.hit]);
        assert.deepStrictEqual(parts('api-shop', 'SHOP'), [['api-', false], ['shop', true]]);
        assert.deepStrictEqual(parts('api-api', 'api'), [['api', true], ['-', false], ['api', true]]);
        assert.deepStrictEqual(parts('a.b', '. ('), [['a', false], ['.', true], ['b', false]]);
        assert.deepStrictEqual(parts('api', ''), [['api', false]]);
    },
    'every project has its own colour, made from its name'() {
        const names = ['alpha', 'beta', 'gamma', 'delta', 'eps', 'zeta', 'eta', 'theta'];
        assert.strictEqual(new Set(Object.values(page.groupHues(names))).size, names.length);
        assert.strictEqual(page.groupHues(['alpha']).alpha, page.groupHues(['alpha']).alpha);
        assert.strictEqual(Object.keys(page.groupHues([...names, 'iota', 'constructor'])).length, 10);
    },
    'arrow keys move through the services'() {
        assert.deepStrictEqual(key('ArrowDown', { index: 1 }), { type: 'focus', index: 2 });
        assert.deepStrictEqual(key('ArrowUp', { index: 1 }), { type: 'focus', index: 0 });
        assert.deepStrictEqual(key('ArrowDown', { index: 4 }), { type: 'focus', index: 4 });
        assert.deepStrictEqual(key('ArrowDown', { index: -1 }), { type: 'focus', index: 0 });
        assert.deepStrictEqual(key('Home', { index: 3 }), { type: 'focus', index: 0 });
        assert.deepStrictEqual(key('End', { index: 0 }), { type: 'focus', index: 4 });
        assert.strictEqual(key('ArrowDown', { index: -1, count: 0 }), null);
        assert.strictEqual(key('Home', { index: -1 }), null);
    },
    'the search field is above the first service'() {
        assert.deepStrictEqual(key('ArrowUp', { index: 0 }), { type: 'search' });
        assert.deepStrictEqual(key('Escape', { index: 3 }), { type: 'search' });
        assert.deepStrictEqual(key('/', { index: -1 }), { type: 'search' });
        assert.deepStrictEqual(key('ArrowDown', { inSearch: true, index: -1 }), { type: 'focus', index: 0 });
    },
    'after a search the arrow keys move the selection, the cursor stays in the field'() {
        const at = { inSearch: true, searching: true, index: -1 };
        assert.deepStrictEqual(key('ArrowDown', at), { type: 'select', by: 1 });
        assert.deepStrictEqual(key('ArrowUp', at), { type: 'select', by: -1 });
        assert.deepStrictEqual(key('Enter', at), { type: 'open' });
        assert.deepStrictEqual(key('Escape', at), { type: 'clear' });
    },
    'text keys stay in the search field'() {
        for (const name of ['/', 'a', 'ArrowLeft', 'ArrowRight', 'Home', 'End']) {
            assert.strictEqual(key(name, { inSearch: true, searching: true, index: -1 }), null, name);
        }
        assert.strictEqual(key('Enter', { inSearch: true, index: -1 }), null);
    },
    'left and right go to the project beside in the cards'() {
        assert.deepStrictEqual(key('ArrowRight', { index: 1 }), { type: 'beside', by: 1 });
        assert.deepStrictEqual(key('ArrowLeft', { index: 1 }), { type: 'beside', by: -1 });
        assert.strictEqual(key('ArrowLeft', { index: -1 }), null);
    },
    'right in the list: opens a project, then the next column, then the next project'() {
        assert.deepStrictEqual(key('ArrowRight', { view: 'list', index: 0, onHeading: true, beside: { left: -1, right: -1, next: 1 } }), { type: 'expand' });
        assert.deepStrictEqual(key('ArrowRight', { view: 'list', index: 1, beside: { left: -1, right: 3, next: 4 } }), { type: 'focus', index: 3 });
        assert.deepStrictEqual(key('ArrowRight', { view: 'list', index: 3, beside: { left: 1, right: -1, next: 4 } }), { type: 'focus', index: 4 });
        assert.strictEqual(key('ArrowRight', { view: 'list', index: 4, beside: { left: 2, right: -1, next: -1 } }), null);
    },
    'left in the list: the column before, then closes the project'() {
        assert.deepStrictEqual(key('ArrowLeft', { view: 'list', index: 3, beside: { left: 1, right: -1, next: 4 } }), { type: 'focus', index: 1 });
        const first = { view: 'list', index: 1, beside: { left: -1, right: 3, next: 4 } };
        assert.deepStrictEqual(key('ArrowLeft', first), { type: 'collapse' });
        assert.strictEqual(key('ArrowLeft', { ...first, searching: true }), null);
        assert.strictEqual(key('ArrowLeft', { ...first, onHeading: true }), null);
    },
    'the neighbours of a list row are in its own project'() {
        const stop = (group, left, top) => ({ group, box: { left, top, bottom: top + 30 } });
        // shop: two columns (3 and 2 rows); blog: closed, one heading; docs: one column
        const stops = [stop('shop', 0, 0), stop('shop', 0, 30), stop('shop', 0, 60), stop('shop', 500, 0), stop('shop', 500, 30),
            stop('blog', 0, 100), stop('docs', 0, 140)];
        const neighbours = index => ({ ...page.listNeighbours(stops, index) });
        assert.deepStrictEqual(neighbours(1), { left: -1, right: 4, next: 5 });
        assert.deepStrictEqual(neighbours(2), { left: -1, right: 4, next: 5 });
        assert.deepStrictEqual(neighbours(3), { left: 0, right: -1, next: 5 });
        assert.deepStrictEqual(neighbours(5), { left: -1, right: -1, next: 6 });
        assert.deepStrictEqual(neighbours(6), { left: -1, right: -1, next: -1 });
    },
    'the service beside is in the next column, at the nearest height'() {
        const box = (left, top) => ({ left, top, bottom: top + 30 });
        const boxes = [box(0, 0), box(0, 30), box(0, 60), box(500, 0), box(500, 30), box(1000, 60)];
        assert.strictEqual(page.besideIndex(boxes, 1, 1), 4);
        assert.strictEqual(page.besideIndex(boxes, 2, 1), 4);
        assert.strictEqual(page.besideIndex(boxes, 4, 1), 5);
        assert.strictEqual(page.besideIndex(boxes, 5, -1), 4);
        assert.strictEqual(page.besideIndex(boxes, 5, 1), 5);
    },
    'an unknown host gets the default icon'() {
        assert.strictEqual(icon('shop.localhost'), 'icon-default');
        assert.strictEqual(icon('constructor.localhost'), 'icon-default');
    },
};

let failed = 0;
for (const [name, run] of Object.entries(tests)) {
    try {
        run();
        console.log(`ok: ${name}`);
    } catch (error) {
        failed = 1;
        console.log(`FAIL: ${name}\n${error.message}`);
    }
}
process.exit(failed);
