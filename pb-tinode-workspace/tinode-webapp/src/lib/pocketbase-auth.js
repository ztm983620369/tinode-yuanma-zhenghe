import LocalStorageUtil from './local-storage.js';
import { PB_AUTH_COLLECTION, PB_BACKEND_URL } from '../config.js';

const PB_AUTH_KEY = 'pb-auth';

function buildUrl(path) {
  return `${PB_BACKEND_URL}${path}`;
}

async function parseResponse(response) {
  let payload = {};
  try {
    payload = await response.json();
  } catch (_) {
    payload = {};
  }

  if (!response.ok) {
    const err = new Error(payload.message || response.statusText || 'PocketBase request failed');
    err.status = response.status;
    err.response = payload;
    throw err;
  }

  return payload;
}

function authHeaders(token, contentType = 'application/json') {
  const headers = {};
  if (contentType) {
    headers['Content-Type'] = contentType;
  }
  if (token) {
    headers['Authorization'] = token;
  }
  return headers;
}

export function getStoredPbAuth() {
  return LocalStorageUtil.getObject(PB_AUTH_KEY);
}

export function savePbAuth(auth, persist) {
  if (persist) {
    LocalStorageUtil.setObject(PB_AUTH_KEY, auth);
  } else {
    LocalStorageUtil.removeItem(PB_AUTH_KEY);
  }
}

export function clearPbAuth() {
  LocalStorageUtil.removeItem(PB_AUTH_KEY);
}

export async function pbAuthWithPassword(identity, password) {
  const response = await fetch(buildUrl(`/api/collections/${encodeURIComponent(PB_AUTH_COLLECTION)}/auth-with-password`), {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({ identity, password })
  });
  return parseResponse(response);
}

export async function pbCreateAuthUser({ email, password, name }) {
  const response = await fetch(buildUrl(`/api/collections/${encodeURIComponent(PB_AUTH_COLLECTION)}/records`), {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({
      email,
      password,
      passwordConfirm: password,
      name: name || ''
    })
  });
  return parseResponse(response);
}

export async function pbRequestPasswordReset(email) {
  const response = await fetch(buildUrl(`/api/collections/${encodeURIComponent(PB_AUTH_COLLECTION)}/request-password-reset`), {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({ email })
  });
  return parseResponse(response);
}

export async function pbConfirmPasswordReset(token, newPassword) {
  const response = await fetch(buildUrl(`/api/collections/${encodeURIComponent(PB_AUTH_COLLECTION)}/confirm-password-reset`), {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({
      token,
      password: newPassword,
      passwordConfirm: newPassword
    })
  });
  return parseResponse(response);
}

export async function pbUpdatePassword(pbAuth, oldPassword, newPassword) {
  if (!pbAuth?.record?.id || !pbAuth?.token) {
    throw new Error('PocketBase session is missing');
  }

  const response = await fetch(buildUrl(`/api/collections/${encodeURIComponent(PB_AUTH_COLLECTION)}/records/${encodeURIComponent(pbAuth.record.id)}`), {
    method: 'PATCH',
    headers: authHeaders(pbAuth.token),
    body: JSON.stringify({
      oldPassword,
      password: newPassword,
      passwordConfirm: newPassword
    })
  });
  return parseResponse(response);
}
