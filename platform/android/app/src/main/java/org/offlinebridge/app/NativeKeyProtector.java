package org.offlinebridge.app;

import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;

import java.security.GeneralSecurityException;
import java.security.KeyStore;
import java.util.Arrays;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

import mobile.SecretProtector;

/** Stores the identity key envelope under an app-only, non-exportable AES key.
 * No secret is logged, backed up or included in an Android public folder. */
public final class NativeKeyProtector implements SecretProtector {
    private static final String ALIAS = "offlinebridge.identity.v1";
    private static final byte[] HEADER = new byte[]{'O','B','K',1};
    private static final int NONCE_LENGTH = 12;
    private static final int TAG_BITS = 128;
    private static final int MAX = 4 << 20;

    private KeyStore keyStore() throws Exception {
        KeyStore store = KeyStore.getInstance("AndroidKeyStore");
        store.load(null);
        return store;
    }

    private SecretKey getKey(boolean mayCreate) throws Exception {
        KeyStore store = keyStore();
        java.security.Key key = store.getKey(ALIAS, null);
        if (key instanceof SecretKey) return (SecretKey) key;
        if (key != null || !mayCreate) throw new GeneralSecurityException("identity key unavailable");
        KeyGenerator generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore");
        generator.init(new KeyGenParameterSpec.Builder(ALIAS,
                KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
                .setKeySize(256)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setRandomizedEncryptionRequired(true)
                .setUserAuthenticationRequired(false)
                .build());
        return generator.generateKey();
    }

    @Override public synchronized byte[] protect(byte[] data) throws Exception {
        if (data == null || data.length == 0 || data.length > MAX) {
            throw new GeneralSecurityException("invalid identity envelope length");
        }
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(Cipher.ENCRYPT_MODE, getKey(true));
        cipher.updateAAD(HEADER);
        byte[] encrypted = cipher.doFinal(data);
        byte[] nonce = cipher.getIV();
        if (nonce == null || nonce.length != NONCE_LENGTH) {
            throw new GeneralSecurityException("unexpected identity envelope nonce length");
        }
        byte[] result = new byte[HEADER.length + NONCE_LENGTH + encrypted.length];
        System.arraycopy(HEADER, 0, result, 0, HEADER.length);
        System.arraycopy(nonce, 0, result, HEADER.length, NONCE_LENGTH);
        System.arraycopy(encrypted, 0, result, HEADER.length + NONCE_LENGTH, encrypted.length);
        Arrays.fill(encrypted, (byte)0);
        return result;
    }

    @Override public synchronized byte[] unprotect(byte[] data) throws Exception {
        if (data == null || data.length < HEADER.length + NONCE_LENGTH + TAG_BITS/8 + 1
                || data.length > MAX + HEADER.length + NONCE_LENGTH + TAG_BITS/8
                || !Arrays.equals(Arrays.copyOf(data, HEADER.length), HEADER)) {
            throw new GeneralSecurityException("invalid identity envelope");
        }
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(Cipher.DECRYPT_MODE, getKey(false),
                new GCMParameterSpec(TAG_BITS, data, HEADER.length, NONCE_LENGTH));
        cipher.updateAAD(HEADER);
        return cipher.doFinal(data, HEADER.length + NONCE_LENGTH,
                data.length - HEADER.length - NONCE_LENGTH);
    }
}
