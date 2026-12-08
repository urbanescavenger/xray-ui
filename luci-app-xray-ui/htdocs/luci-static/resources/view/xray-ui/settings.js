'use strict';
'require view';
'require form';
'require poll';
'require rpc';
'require uci';
'require ui';

const callUpdateStatus = rpc.declare({
	object: 'xray-ui',
	method: 'update_status',
	expect: {}
});

const callUpdateCheck = rpc.declare({
	object: 'xray-ui',
	method: 'update_check',
	expect: {}
});

const callUpdateStart = rpc.declare({
	object: 'xray-ui',
	method: 'update_start',
	expect: {}
});

function updateSection(initial) {
	let state = {
		current: (initial && initial.current_version) || '',
		latest: (initial && initial.latest) || '',
		stage: (initial && initial.updating) ? 'updating'
			: ((initial && initial.state) || 'idle'),
		message: (initial && initial.message) || '',
		notified: false
	};

	const currentText = E('span', { style: 'font-variant-numeric:tabular-nums' }, state.current || '—');
	const latestText = E('span', { style: 'font-variant-numeric:tabular-nums' }, state.latest || '—');
	const hintText = E('span', { 'class': 'cbi-value-description' });
	const actionButton = E('button', {
		type: 'button',
		'class': 'btn cbi-button cbi-button-apply'
	}, _('Check for updates'));

	function render() {
		let label = _('Check for updates');
		let disabled = false;
		let hint = state.message || '';

		switch (state.stage) {
		case 'checking':
			label = _('Checking…');
			disabled = true;
			break;
		case 'available':
			label = _('Online update');
			hint = _('The panel and Xray will restart briefly during the update.');
			break;
		case 'updating':
			label = _('Updating…');
			disabled = true;
			hint = state.message || _('Downloading and replacing the panel…');
			break;
		case 'done':
			label = _('Check for updates');
			hint = state.message || _('Update finished.');
			break;
		case 'error':
			label = _('Check for updates');
			hint = state.message || _('Update failed');
			break;
		case 'latest':
			label = _('Check for updates');
			hint = state.message || _('Already up to date.');
			break;
		default:
			label = _('Check for updates');
			hint = state.message || '';
		}

		currentText.textContent = state.current || '—';
		latestText.textContent = state.latest || '—';
		actionButton.textContent = label;
		actionButton.disabled = disabled;
		actionButton.className = 'btn cbi-button ' +
			((state.stage == 'available') ? 'cbi-button-apply' : '');
		hintText.textContent = hint;
		hintText.hidden = (hint == '');
	}

	function refresh() {
		return L.resolveDefault(callUpdateStatus(), null).then(function(status) {
			if (!status)
				return;

			if (status.current_version)
				state.current = status.current_version;
			if (status.latest)
				state.latest = status.latest;

			if (status.updating) {
				state.stage = 'updating';
				state.message = status.message || state.message;
			}
			else if (state.stage == 'updating') {
				if (status.state == 'done') {
					state.stage = 'done';
					state.message = status.message || _('Update finished.');
					if (!state.notified) {
						state.notified = true;
						ui.addNotification(null, E('p', {}, _('Update finished. Reopen the panel to use the new version.')));
					}
				}
				else {
					state.stage = 'error';
					state.message = status.message || _('Update failed');
				}
			}

			render();
		}).catch(function() {});
	}

	function runCheck() {
		if (state.stage == 'checking' || state.stage == 'updating')
			return Promise.resolve();

		state.stage = 'checking';
		state.message = '';
		render();

		return callUpdateCheck().then(function(result) {
			if (!result || result.ok !== true)
				throw new Error((result && result.error) || _('Check failed'));

			if (result.current)
				state.current = result.current;
			if (result.latest)
				state.latest = result.latest;

			if (result.available) {
				state.stage = 'available';
				state.message = _('A new version is available.');
			}
			else {
				state.stage = 'latest';
				state.message = _('Already up to date.');
			}
		}).catch(function(e) {
			state.stage = 'error';
			state.message = (e && e.message) || _('Check failed');
		}).then(render);
	}

	function startUpdate() {
		if (state.stage != 'available')
			return Promise.resolve();

		if (!confirm(_('Download and install the latest release? The panel and Xray will restart briefly.')))
			return Promise.resolve();

		state.stage = 'updating';
		state.message = _('Starting update…');
		render();

		return callUpdateStart().then(function(result) {
			if (!result || result.started !== true)
				throw new Error((result && result.error) || _('Update could not be started'));

			ui.addNotification(null, E('p', {}, _('Update started.')));
			return refresh();
		}).catch(function(e) {
			state.stage = 'error';
			state.message = (e && e.message) || _('Update failed');
			render();
		});
	}

	actionButton.addEventListener('click', function() {
		if (state.stage == 'available')
			return startUpdate();
		return runCheck();
	});

	poll.add(refresh, 3);
	render();

	return E('div', { 'class': 'cbi-section' }, [
		E('h3', {}, _('Online update')),
		E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, _('Current version')),
			E('div', { 'class': 'cbi-value-field' }, [ currentText ])
		]),
		E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, _('Latest version')),
			E('div', { 'class': 'cbi-value-field' }, [ latestText ])
		]),
		E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, _('Update status')),
			E('div', { 'class': 'cbi-value-field' }, [ actionButton, hintText ])
		]),
		E('p', { 'class': 'cbi-value-description' },
			_('On OpenWrt it installs the matching apk/ipk package from the latest GitHub release; script installs replace the panel binary/core from the tar.gz. The service restarts when the update finishes.'))
	]);
}

function openPanel() {
	const byId = (name) => document.querySelector('[name="cbid.xray-ui.main.' + name + '"]');

	const listen = (byId('listen') && byId('listen').value) || 'auto';
	const port = (byId('port') && byId('port').value) || '54321';
	const base = (byId('web_base_path') && byId('web_base_path').value) || '/';
	const cert = (byId('cert_file') && byId('cert_file').value) || '';

	let host = window.location.hostname;
	if (listen != 'auto' && listen != '' && listen != '0.0.0.0' && listen != '::')
		host = listen;

	if (host.indexOf(':') >= 0 && host.charAt(0) != '[')
		host = '[' + host + ']';

	let path = base;
	if (path.charAt(0) != '/')
		path = '/' + path;
	if (path.charAt(path.length - 1) != '/')
		path += '/';

	window.open((cert ? 'https' : 'http') + '://' + host + ':' + port + path, '_blank');
}

return view.extend({
	load: function() {
		return Promise.all([
			uci.load('xray-ui'),
			L.resolveDefault(callUpdateStatus(), null)
		]);
	},

	render: function(data) {
		let m, s, o;

		m = new form.Map('xray-ui', _('Xray-UI'),
			_('LuCI only configures the panel service and its core parameters. Inbounds, users, traffic, subscriptions and the remaining options stay in the panel web UI.'));

		s = m.section(form.NamedSection, 'main', 'xray-ui');
		s.addremove = false;

		o = s.option(form.Flag, 'enabled', _('Enable service'),
			_('Start xray-ui at boot and keep it running under procd.'));
		o.default = '0';
		o.rmempty = false;

		o = s.option(form.Value, 'port', _('Panel port'),
			_('The port the panel listens on. Default 54321.'));
		o.datatype = 'port';
		o.default = '54321';
		o.rmempty = false;

		o = s.option(form.Value, 'listen', _('Listen address'),
			_('auto uses the router LAN IP. Plain HTTP is only exposed on private addresses; 0.0.0.0 needs a TLS certificate, otherwise the panel falls back to 127.0.0.1.'));
		o.default = 'auto';
		o.placeholder = 'auto';
		o.rmempty = false;

		o = s.option(form.Value, 'web_base_path', _('Web base path'),
			_('URL prefix of the panel, for example / or /xui/.'));
		o.default = '/';
		o.rmempty = false;

		o = s.option(form.Value, 'username', _('Panel username'));
		o.default = 'admin';
		o.rmempty = false;

		o = s.option(form.Value, 'password', _('Panel password'),
			_('Leave empty to keep the current panel password. To change the username or password, fill in both fields; they are applied on Save & Apply.'));
		o.password = true;
		o.rmempty = true;

		o = s.option(form.Value, 'cert_file', _('TLS certificate file'),
			_('Optional. Public certificate (PEM). Must be used together with the private key.'));
		o.rmempty = true;

		o = s.option(form.Value, 'key_file', _('TLS private key file'),
			_('Optional. Private key (PEM) for the certificate above.'));
		o.rmempty = true;

		o = s.option(form.Value, 'ca_file', _('mTLS CA file'),
			_('Optional. Client CA for mutual TLS. Requires the certificate and key above.'));
		o.rmempty = true;

		o = s.option(form.Value, 'core_path', _('Xray core path'),
			_('Optional. Leave empty to use the bundled core, or automatically use /usr/bin/xray when the package was built without one.'));
		o.rmempty = true;

		o = s.option(form.ListValue, 'log_level', _('Log level'));
		o.value('debug', _('Debug'));
		o.value('info', _('Info'));
		o.value('warn', _('Warning'));
		o.value('error', _('Error'));
		o.default = 'info';
		o.rmempty = false;

		o = s.option(form.Button, '_open', _('Open panel'),
			_('Opens the panel in a new tab using the values currently in the form. Save & Apply first if you changed them.'));
		o.onclick = function() {
			openPanel();
		};

		const section = updateSection(data[1] || {});
		const rendered = m.render();

		// LuCI's form.Map.render() returns a Promise in some releases and a
		// DOM node in others; support both instead of calling appendChild
		// blindly.
		if (rendered && typeof rendered.appendChild === 'function') {
			rendered.appendChild(section);
			return rendered;
		}

		return Promise.resolve(rendered).then(function(node) {
			node.appendChild(section);
			return node;
		});
	}
});
