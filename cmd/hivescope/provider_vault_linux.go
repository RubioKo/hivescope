// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux && !android && cgo

package main

/*
#cgo pkg-config: libsecret-1
#include <libsecret/secret.h>
#include <stdlib.h>
#include <string.h>

static gboolean query_provider_vault(const gchar *pin, unsigned char *seed_hex,
                                     GCancellable *cancel) {
	// Each lookup creates fresh proxies. The command has no GLib main loop
	// to refresh cached lock state between a handshake and its next poll.
	SecretService *service = secret_service_open_sync(SECRET_TYPE_SERVICE,
		"org.freedesktop.secrets", SECRET_SERVICE_NONE, cancel, NULL);
	if (service == NULL)
		return FALSE;
	// Some libsecret versions allow an environment override of the bus name.
	if (g_strcmp0(g_dbus_proxy_get_name(G_DBUS_PROXY(service)), "org.freedesktop.secrets") != 0) {
		g_object_unref(service);
		return FALSE;
	}

	SecretCollection *login = secret_collection_for_alias_sync(service, "login", SECRET_COLLECTION_NONE, cancel, NULL);
	GList *items = NULL;
	SecretValue *value = NULL;
	gboolean ok = FALSE;
	// GNOME registers the login alias for its persistent login collection.
	// Reject an alias that resolves to any other collection.
	if (login == NULL || secret_collection_get_locked(login))
		goto out;
	const gchar *path = g_dbus_proxy_get_object_path(G_DBUS_PROXY(login));
	if (!g_str_equal(path, "/org/freedesktop/secrets/collection/login"))
		goto out;

	GHashTable *attributes = g_hash_table_new(g_str_hash, g_str_equal);
	g_hash_table_insert(attributes, "application", "hivescope");
	g_hash_table_insert(attributes, "provider", (gpointer)pin);
	// SEARCH_ALL includes locked matches. Never request UNLOCK or load
	// secrets as part of a search. Only one enrolled item may match.
	items = secret_collection_search_sync(login, NULL, attributes, SECRET_SEARCH_ALL, cancel, NULL);
	g_hash_table_unref(attributes);
	if (items == NULL || items->next != NULL || secret_item_get_locked(items->data))
		goto out;
	if (seed_hex == NULL) {
		ok = TRUE;
		goto out;
	}
	if (!secret_item_load_secret_sync(items->data, cancel, NULL))
		goto out;
	value = secret_item_get_secret(items->data);
	if (value != NULL) {
		gsize size = 0;
		const gchar *data = secret_value_get(value, &size);
		if (data != NULL && size == 64) {
			memcpy(seed_hex, data, size);
			ok = TRUE;
		}
	}
out:
	if (value != NULL)
		secret_value_unref(value);
	g_list_free_full(items, g_object_unref);
	g_clear_object(&login);
	g_object_unref(service);
	return ok;
}
*/
import "C"

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"time"
	"unsafe"

	"github.com/libp2p/go-libp2p/core/crypto"
)

func loadProviderIdentity(ctx context.Context, pin [32]byte) (crypto.PrivKey, error) {
	var encoded [2 * ed25519.SeedSize]byte
	defer clear(encoded[:])
	if err := queryProviderVault(ctx, pin, (*C.uchar)(&encoded[0])); err != nil {
		return nil, err
	}
	return decodeProviderIdentity(encoded[:], pin)
}

func checkProviderVault(ctx context.Context, pin [32]byte) error {
	return queryProviderVault(ctx, pin, nil)
}

func queryProviderVault(ctx context.Context, pin [32]byte, encoded *C.uchar) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	cPin := C.CString(hex.EncodeToString(pin[:]))
	defer C.free(unsafe.Pointer(cPin))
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
	ok := C.query_provider_vault(cPin, encoded, cancellable)
	if err := ctx.Err(); err != nil {
		return err
	}
	if ok == 0 {
		return errProviderIdentity
	}
	return nil
}
