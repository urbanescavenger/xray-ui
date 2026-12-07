'use strict';
'require view';
'require form';
'require uci';
'require ui';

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
		return uci.load('xray-ui');
	},

	render: function() {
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

		return m.render();
	}
});
