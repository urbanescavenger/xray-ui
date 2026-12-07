'use strict';
'require view';
'require poll';
'require rpc';
'require uci';
'require ui';

const callStatus = rpc.declare({
	object: 'xray-ui',
	method: 'status',
	expect: {}
});

const callStart = rpc.declare({
	object: 'xray-ui',
	method: 'start',
	expect: {}
});

const callStop = rpc.declare({
	object: 'xray-ui',
	method: 'stop',
	expect: {}
});

const callRestart = rpc.declare({
	object: 'xray-ui',
	method: 'restart',
	expect: {}
});

function panelUrl(status) {
	let listen = (status && status.host) ||
		(status && status.listen) || uci.get('xray-ui', 'main', 'listen') || 'auto';
	let host = window.location.hostname;

	if (listen != 'auto' && listen != '' && listen != '0.0.0.0' && listen != '::')
		host = listen;

	if (host.indexOf(':') >= 0 && host.charAt(0) != '[')
		host = '[' + host + ']';

	let scheme = (status && status.scheme) ||
		(uci.get('xray-ui', 'main', 'cert_file') ? 'https' : 'http');
	let port = (status && status.port) ||
		uci.get('xray-ui', 'main', 'port') || '54321';
	let base = (status && status.web_base_path) ||
		uci.get('xray-ui', 'main', 'web_base_path') || '/';

	if (base.charAt(0) != '/')
		base = '/' + base;
	if (base.charAt(base.length - 1) != '/')
		base += '/';

	return scheme + '://' + host + ':' + port + base;
}

return view.extend({
	load: function() {
		return Promise.all([
			uci.load('xray-ui'),
			L.resolveDefault(callStatus(), null)
		]);
	},

	render: function(data) {
		const initial = data[1] || {};
		let status = initial;

		const statusNode = E('span', {});
		const urlNode = E('code', {});
		const versionNode = E('span', {});
		const openButton = E('button', {
			type: 'button',
			'class': 'btn cbi-button cbi-button-apply'
		}, _('Open panel'));

		function update(st) {
			status = st || {};
			statusNode.replaceChildren(
				E('b', { style: 'color:%s'.format(status.running ? 'green' : 'red') },
					status.running ? _('RUNNING') : _('NOT RUNNING')),
				'  ',
				E('span', { 'class': 'cbi-value-description' },
					status.enabled ? _('service enabled') : _('service disabled'))
			);

			const url = panelUrl(status);
			urlNode.textContent = status.enabled ? url : _('Disabled');
			openButton.disabled = !status.enabled;
			versionNode.textContent = status.version || '—';
			startButton.disabled = !status.enabled;
			restartButton.disabled = !status.enabled;
			stopButton.disabled = !status.running;
		}

		function refresh() {
			return callStatus().then(update).catch(function() {});
		}

		function action(fn, label) {
			return fn().then(function(result) {
				if (!result || result.ok !== true)
					throw new Error((result && result.error) || _('Request failed'));

				ui.addNotification(null, E('p', {}, label));
				return refresh();
			}).catch(function(e) {
				ui.addNotification(null, E('p', {}, e.message || _('Request failed')));
			});
		}

		openButton.addEventListener('click', function() {
			window.open(panelUrl(status), '_blank');
		});

		const startButton = E('button', { type: 'button', 'class': 'btn cbi-button' }, _('Start'));
		const stopButton = E('button', { type: 'button', 'class': 'btn cbi-button' }, _('Stop'));
		const restartButton = E('button', { type: 'button', 'class': 'btn cbi-button' }, _('Restart'));

		startButton.addEventListener('click', function() {
			return action(callStart, _('Service started.'));
		});
		stopButton.addEventListener('click', function() {
			return action(callStop, _('Service stopped.'));
		});
		restartButton.addEventListener('click', function() {
			return action(callRestart, _('Service restarted.'));
		});

		update(status);

		poll.add(refresh, 3);

		return E([], [
			E('h2', {}, _('Operations Console')),
			E('div', { 'class': 'cbi-section' }, [
				E('p', { 'class': 'cbi-section-descr' },
					_('This page starts and stops the standalone xray-ui panel and opens it. Inbound, user, traffic and subscription management all happen in the panel itself.')),
				E('div', { 'class': 'cbi-section' }, [
					E('p', {}, [ E('strong', {}, _('Run status') + ': '), statusNode ]),
					E('p', {}, [
						E('strong', {}, _('Panel address') + ': '),
						urlNode
					]),
					E('p', {}, [
						E('strong', {}, _('Panel version') + ': '),
						versionNode
					]),
					E('p', {}, [
						openButton, ' ',
						startButton, ' ',
						stopButton, ' ',
						restartButton
					]),
					E('p', { 'class': 'muted' }, [
						_('Panel parameters (port, listen address, web path, credentials, TLS) are configured in '),
						E('a', { href: L.url('admin/services/xray-ui/settings') }, _('Settings')),
						'.'
					])
				])
			])
		]);
	},

	handleSaveApply: null,
	handleSave: null,
	handleReset: null
});
