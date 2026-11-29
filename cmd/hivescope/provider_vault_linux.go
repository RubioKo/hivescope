// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

/*
#cgo pkg-config: libsecret-1
// libsecret exposes its D-Bus object-path accessors under this opt-in.
#define SECRET_API_SUBJECT_TO_CHANGE
#include <libsecret/secret.h>
#include <stdlib.h>
#include <string.h>

typedef enum { VAULT_CHECK, VAULT_LOAD, VAULT_CREATE, VAULT_FIND } VaultAction;
typedef enum { VAULT_UNAVAILABLE, VAULT_OK, VAULT_WRITE_UNCERTAIN, VAULT_MISSING } VaultResult;

static VaultResult access_vault(const gchar *attribute, const gchar *selector, const gchar *label,
                                unsigned char *encoded, gsize length, VaultAction action,
                                GCancellable *cancel) {
	// Each lookup creates fresh proxies. The command has no GLib main loop
	// to refresh cached lock state between a handshake and its next poll.
	GMainContext *context = g_main_context_new();
	g_main_context_push_thread_default(context);
	SecretService *service = secret_service_open_sync(SECRET_TYPE_SERVICE,
		"org.freedesktop.secrets", SECRET_SERVICE_NONE, cancel, NULL);
	SecretCollection *login = NULL;
	GList *items = NULL;
	SecretValue *value = NULL;
	GHashTable *attributes = NULL;
	GError *search_error = NULL;
	GDBusConnection *create_bus = NULL;
	const char *create_name = NULL;
	VaultResult result = VAULT_UNAVAILABLE;
	// Some libsecret versions allow an environment override of the bus name.
	if (service == NULL || g_strcmp0(g_dbus_proxy_get_name(G_DBUS_PROXY(service)), "org.freedesktop.secrets") != 0)
		goto out;
	// Address GNOME's persistent login collection directly.
	login = secret_collection_new_for_dbus_path_sync(service, "/org/freedesktop/secrets/collection/login",
		SECRET_COLLECTION_NONE, cancel, NULL);
	if (login == NULL || secret_collection_get_locked(login))
		goto out;

	// Two destinations can share this keyring despite having different
	// parent directory locks. Serialize search + create on the keyring's bus.
	if (g_str_equal(attribute, "restored-authority"))
		create_name = "org.hivescope.RestoreAuthority";
	else if (g_str_equal(attribute, "first-reader"))
		create_name = "org.hivescope.FirstReader";
	else if (g_str_equal(attribute, "snapshot-keys"))
		create_name = "org.hivescope.SnapshotKeys";
	if (action == VAULT_CREATE && create_name != NULL) {
		GDBusConnection *bus = g_dbus_proxy_get_connection(G_DBUS_PROXY(service));
		GVariant *reply = g_dbus_connection_call_sync(bus, "org.freedesktop.DBus", "/org/freedesktop/DBus",
			"org.freedesktop.DBus", "RequestName", g_variant_new("(su)", create_name,
				(guint32)G_BUS_NAME_OWNER_FLAGS_DO_NOT_QUEUE), G_VARIANT_TYPE("(u)"),
			G_DBUS_CALL_FLAGS_NONE, -1, cancel, NULL);
		if (reply == NULL)
			goto out;
		guint32 status = 0;
		g_variant_get(reply, "(u)", &status);
		g_variant_unref(reply);
		if (status != 1) // DBUS_REQUEST_NAME_REPLY_PRIMARY_OWNER
			goto out;
		create_bus = bus;
	}

	attributes = g_hash_table_new(g_str_hash, g_str_equal);
	g_hash_table_insert(attributes, "application", "hivescope");
	g_hash_table_insert(attributes, (gpointer)attribute, (gpointer)selector);
	// SEARCH_ALL includes locked matches. Never request UNLOCK or load
	// secrets as part of a search. Only one enrolled item may match.
	items = secret_collection_search_sync(login, NULL, attributes, SECRET_SEARCH_ALL, cancel, &search_error);
	if (search_error != NULL)
		goto out;
	if (action == VAULT_FIND && items == NULL) {
		result = VAULT_MISSING;
		goto out;
	}
	if (action == VAULT_CREATE) {
		if (items != NULL || g_cancellable_is_cancelled(cancel))
			goto out;
		value = secret_value_new((const gchar *)encoded, length, "text/plain");
		// GNOME's CreateItem rejects a locked collection. Never request
		// replacement: a concurrent matching item must retain its value.
		SecretItem *created = secret_item_create_sync(login, NULL, attributes,
			label, value, SECRET_ITEM_CREATE_NONE, cancel, NULL);
		result = created != NULL ? VAULT_OK : VAULT_WRITE_UNCERTAIN;
		g_clear_object(&created);
		goto out;
	}
	if (items == NULL || items->next != NULL || secret_item_get_locked(items->data))
		goto out;
	if (action == VAULT_CHECK) {
		result = VAULT_OK;
		goto out;
	}
	if (!secret_item_load_secret_sync(items->data, cancel, NULL))
		goto out;
	value = secret_item_get_secret(items->data);
	if (value != NULL) {
		gsize size = 0;
		const gchar *data = secret_value_get(value, &size);
		if (data != NULL && size == length) {
			memcpy(encoded, data, size);
			result = VAULT_OK;
		}
	}
out:
	if (create_bus != NULL) {
		GVariant *reply = g_dbus_connection_call_sync(create_bus, "org.freedesktop.DBus", "/org/freedesktop/DBus",
			"org.freedesktop.DBus", "ReleaseName", g_variant_new("(s)", create_name), G_VARIANT_TYPE("(u)"),
			G_DBUS_CALL_FLAGS_NONE, -1, NULL, NULL);
		g_clear_pointer(&reply, g_variant_unref);
	}
	g_clear_error(&search_error);
	g_clear_pointer(&attributes, g_hash_table_unref);
	if (value != NULL)
		secret_value_unref(value);
	g_list_free_full(items, g_object_unref);
	g_clear_object(&login);
	if (service != NULL) {
		// A key load opens a session; libsecret releases its local key when
		// unreferenced. Tell the keyring to release the corresponding remote
		// session as well, even while other lookups keep the same bus alive.
		const gchar *session = secret_service_get_session_dbus_path(service);
		if (session != NULL) {
			GDBusProxy *proxy = G_DBUS_PROXY(service);
			g_dbus_connection_call(g_dbus_proxy_get_connection(proxy), g_dbus_proxy_get_name(proxy),
				session, "org.freedesktop.Secret.Session", "Close", NULL, NULL,
				G_DBUS_CALL_FLAGS_NO_AUTO_START, -1, NULL, NULL, NULL);
		}
		g_object_unref(service);
	}
	// GDBus can queue cleanup callbacks on the proxy's creating context.
	while (g_main_context_iteration(context, FALSE)) {}
	g_main_context_pop_thread_default(context);
	g_main_context_unref(context);
	return result;
}
*/
import "C"

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"time"
	"unsafe"

	"github.com/libp2p/go-libp2p/core/crypto"
)

const (
	vaultCheck  = C.VAULT_CHECK
	vaultLoad   = C.VAULT_LOAD
	vaultFind   = C.VAULT_FIND
	vaultCreate = C.VAULT_CREATE
)

// Only the lookup attribute and its public value identify an item. The
// generic label helps the user recognize it without exposing file names.
type keyringItem struct {
	attribute, selector, label string
	unavailable                error
}

func providerKeyringItem(pin [32]byte) keyringItem {
	return keyringItem{"provider", hex.EncodeToString(pin[:]), "HiveScope provider identity", errProviderIdentity}
}

func loadProviderIdentity(ctx context.Context, pin [32]byte) (crypto.PrivKey, error) {
	var encoded [2 * ed25519.SeedSize]byte
	defer clear(encoded[:])
	if err := accessVault(ctx, providerKeyringItem(pin), encoded[:], vaultLoad); err != nil {
		return nil, err
	}
	return decodeProviderIdentity(encoded[:], pin)
}

func checkProviderVault(ctx context.Context, pin [32]byte) error {
	return accessVault(ctx, providerKeyringItem(pin), nil, vaultCheck)
}

var errVaultWriteUncertain = errors.New("could not confirm the keyring write")
var errVaultMissing = errors.New("keyring item is missing")

// The caller owns seed. Once creation has been attempted it must retain the
// matching public enrollment even if the write or its read-back loses a reply.
func storeNewProviderIdentity(ctx context.Context, pin [32]byte, seed []byte) error {
	if !seedMatchesKey(seed, pin) {
		return errProviderIdentity
	}
	var encoded [2 * ed25519.SeedSize]byte
	defer clear(encoded[:])
	hex.Encode(encoded[:], seed)
	if err := accessVault(ctx, providerKeyringItem(pin), encoded[:], vaultCreate); err != nil {
		return err
	}
	key, err := loadProviderIdentity(ctx, pin)
	if err != nil {
		return errVaultWriteUncertain
	}
	clearProviderIdentity(key)
	return nil
}

func accessVault(ctx context.Context, item keyringItem, encoded []byte, action C.VaultAction) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	attribute := C.CString(item.attribute)
	defer C.free(unsafe.Pointer(attribute))
	selector := C.CString(item.selector)
	defer C.free(unsafe.Pointer(selector))
	label := C.CString(item.label)
	defer C.free(unsafe.Pointer(label))
	cancellable := C.g_cancellable_new()
	defer C.g_object_unref(C.gpointer(unsafe.Pointer(cancellable)))
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		C.g_cancellable_cancel(cancellable)
		close(done)
	})
	defer func() {
		if !stop() {
			<-done
		}
	}()
	result := C.access_vault(attribute, selector, label, (*C.uchar)(unsafe.SliceData(encoded)), C.gsize(len(encoded)), action, cancellable)
	if result == C.VAULT_WRITE_UNCERTAIN {
		return errVaultWriteUncertain
	}
	if result == C.VAULT_OK && action == C.VAULT_CREATE {
		// A concurrent cancellation cannot turn an acknowledged write into
		// a pre-write failure. The caller verifies the persisted identity.
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if result == C.VAULT_MISSING {
		return errVaultMissing
	}
	if result != C.VAULT_OK {
		return item.unavailable
	}
	return nil
}
