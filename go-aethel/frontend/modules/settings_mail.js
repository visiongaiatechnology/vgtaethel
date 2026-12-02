// Secure mail account (IMAP/SMTP) settings card, moved verbatim from ./settings.js
// (repository 500-line rule). settings.js stays the public entry; it imports the two
// entry points it calls (setupSettingsUIEvents and loadSettingsStatus).
import { state } from './state.js';
import { t } from './i18n.js';
function installMailSettingsCard() {
	if (document.getElementById('settings-mail-card')) return;
	const layout = document.querySelector('.settings-layout .settings-col:last-child');
	if (!layout) return;
	const card = document.createElement('section');
	card.id = 'settings-mail-card';
	card.className = 'settings-card glass-card';
	const title = document.createElement('h4');
	title.className = 'ds-section-title';
	title.dataset.i18n = 'settings.mailTitle';
	title.textContent = t('settings.mailTitle');
	const hint = document.createElement('p');
	hint.className = 'settings-hint';
	hint.dataset.i18n = 'settings.mailHint';
	hint.textContent = t('settings.mailHint');
	const status = document.createElement('div');
	status.id = 'settings-mail-status';
	status.className = 'settings-feedback';
	status.dataset.i18n = 'settings.mailUnconf';
	status.textContent = t('settings.mailUnconf');
	const fields = document.createElement('div');
	fields.className = 'settings-provider-key-grid';
	const addField = (id, labelText, type = 'text', placeholder = '', i18nKey = '') => {
		const wrap = document.createElement('label');
		wrap.className = 'settings-field ds-field';
		const label = document.createElement('span');
		label.className = 'ds-label';
		if (i18nKey) { label.dataset.i18n = i18nKey; label.textContent = t(i18nKey); }
		else label.textContent = labelText;
		const input = document.createElement('input');
		input.id = id;
		input.type = type;
		input.className = 'settings-input';
		input.placeholder = placeholder;
		input.autocomplete = 'off';
		wrap.append(label, input);
		fields.append(wrap);
		return input;
	};
	addField('settings-mail-address', 'E-Mail-Adresse', 'email', 'name@example.com', 'settings.mailAddr');
	addField('settings-mail-name', 'Anzeigename', 'text', 'Aethel Operator', 'settings.mailName');
	addField('settings-mail-user', 'Benutzername', 'text', 'name@example.com', 'settings.mailUser');
	addField('settings-mail-password', 'Passwort / App-Passwort', 'password', '•••', 'settings.mailPass');
	addField('settings-mail-imap-host', 'IMAP Host', 'text', 'imap.example.com');
	addField('settings-mail-imap-port', 'IMAP TLS Port', 'number', '993');
	addField('settings-mail-smtp-host', 'SMTP Host', 'text', 'smtp.example.com');
	addField('settings-mail-smtp-port', 'SMTP Port', 'number', '587');
	const securityWrap = document.createElement('label');
	securityWrap.className = 'settings-field ds-field';
	const securityLabel = document.createElement('span');
	securityLabel.className = 'ds-label';
	securityLabel.textContent = 'SMTP Transport';
	const securitySelect = document.createElement('select');
	securitySelect.id = 'settings-mail-security';
	securitySelect.className = 'settings-input';
	[['starttls', 'STARTTLS'], ['tls', 'TLS (Port 465)']].forEach(([value, text]) => {
		const option = document.createElement('option');
		option.value = value;
		option.textContent = text;
		securitySelect.append(option);
	});
	securityWrap.append(securityLabel, securitySelect);
	fields.append(securityWrap);
	const actions = document.createElement('div');
	actions.className = 'persona-registry-actions';
	const save = document.createElement('button');
	save.type = 'button';
	save.className = 'cyber-button font-mono';
	save.dataset.i18n = 'settings.mailSave';
	save.textContent = t('settings.mailSave');
	save.addEventListener('click', () => saveMailConfig());
	const test = document.createElement('button');
	test.type = 'button';
	test.className = 'cyber-button font-mono';
	test.dataset.i18n = 'settings.mailTest';
	test.textContent = t('settings.mailTest');
	test.addEventListener('click', () => testMailConfig());
	const remove = document.createElement('button');
	remove.type = 'button';
	remove.className = 'cyber-button font-mono ds-btn-danger';
	remove.dataset.i18n = 'settings.mailDel';
	remove.textContent = t('settings.mailDel');
	remove.addEventListener('click', () => removeMailConfig());
	actions.append(save, test, remove);
	card.append(title, hint, status, fields, actions);
	layout.append(card);
}

async function loadMailConfig() {
	const status = document.getElementById('settings-mail-status');
	if (!status) return;
	try {
		const response = await fetch(`${state.API_BASE}/v1/mail/config`);
		if (!response.ok) throw new Error(await response.text());
		const payload = await response.json();
		if (!payload.configured || !payload.config) {
			status.dataset.i18n = 'settings.mailUnconf';
			status.textContent = t('settings.mailUnconf');
			status.className = 'settings-feedback';
			return;
		}
		const config = payload.config;
		const values = {
			'settings-mail-address': config.email,
			'settings-mail-name': config.display_name,
			'settings-mail-user': config.username,
			'settings-mail-imap-host': config.imap_host,
			'settings-mail-imap-port': config.imap_port,
			'settings-mail-smtp-host': config.smtp_host,
			'settings-mail-smtp-port': config.smtp_port,
			'settings-mail-security': config.smtp_security,
		};
		Object.entries(values).forEach(([id, value]) => { const element = document.getElementById(id); if (element) element.value = value ?? ''; });
		const password = document.getElementById('settings-mail-password');
		if (password) password.value = '';
		status.textContent = 'KONFIGURIERT · TLS GESCHÜTZT';
		status.className = 'settings-feedback success';
	} catch (error) {
		status.textContent = `STATUSFEHLER: ${error.message}`;
		status.className = 'settings-feedback error';
	}
}

function mailConfigPayload() {
	const value = id => document.getElementById(id)?.value.trim() || '';
	const password = document.getElementById('settings-mail-password')?.value || '';
	return {
		config: {
			enabled: true,
			email: value('settings-mail-address'),
			display_name: value('settings-mail-name'),
			username: value('settings-mail-user'),
			imap_host: value('settings-mail-imap-host'),
			imap_port: Number(value('settings-mail-imap-port') || 993),
			smtp_host: value('settings-mail-smtp-host'),
			smtp_port: Number(value('settings-mail-smtp-port') || 587),
			smtp_security: value('settings-mail-security') || 'starttls',
		},
		password,
	};
}

async function saveMailConfig() {
	const status = document.getElementById('settings-mail-status');
	try {
		const response = await fetch(`${state.API_BASE}/v1/mail/config`, { method: 'PUT', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(mailConfigPayload()) });
		if (!response.ok) throw new Error((await response.text()).trim());
		if (status) { status.textContent = 'KONTO VERSCHLÜSSELT GESPEICHERT'; status.className = 'settings-feedback success'; }
		await loadMailConfig();
	} catch (error) {
		if (status) { status.textContent = `SPEICHERN FEHLGESCHLAGEN: ${error.message}`; status.className = 'settings-feedback error'; }
	}
}

async function testMailConfig() {
	const status = document.getElementById('settings-mail-status');
	if (status) { status.textContent = 'IMAP TLS TEST LÄUFT…'; status.className = 'settings-feedback'; }
	try {
		const response = await fetch(`${state.API_BASE}/v1/mail/test`, { method: 'POST' });
		if (!response.ok) throw new Error((await response.text()).trim());
		if (status) { status.textContent = 'IMAP VERBINDUNG GESUND'; status.className = 'settings-feedback success'; }
	} catch (error) {
		if (status) { status.textContent = `IMAP TEST FEHLGESCHLAGEN: ${error.message}`; status.className = 'settings-feedback error'; }
	}
}

async function removeMailConfig() {
	if (!confirm('E-Mail-Konto und lokal gespeichertes Passwort wirklich entfernen?')) return;
	const response = await fetch(`${state.API_BASE}/v1/mail/config`, { method: 'DELETE' });
	if (!response.ok) return;
	await loadMailConfig();
}

export { installMailSettingsCard, loadMailConfig };
