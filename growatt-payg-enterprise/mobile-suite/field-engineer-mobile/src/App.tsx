/**
 * @fileoverview Field Engineer Installation Form (React Native / Expo)
 * Application: mobile-suite/field-engineer-mobile
 * Purpose: COREN-certified field engineers look up a customer by reference number,
 * record the installed inverter, solar panels, battery and protections, measured
 * commissioning tests, the two mandatory evidence photos, and sign off with e-signature.
 */
import React, { useState } from 'react';
import {
  SafeAreaView, ScrollView, View, Text, TextInput, TouchableOpacity, StyleSheet,
} from 'react-native';

type AssetKind = 'INVERTER' | 'PANEL' | 'BATTERY' | 'PROTECTION';
interface AssetRow {
  kind: AssetKind; type: string; model: string; brand?: string;
  capacity_value?: string; capacity_unit?: string; serial?: string; quantity?: string;
}
interface TestRow { code: string; measured_value: string; unit?: string; measured_bool?: boolean; }

const MANDATORY_TESTS: { code: string; label: string; unit: string; kind: 'num' | 'bool' }[] = [
  { code: 'EARTHING_RESISTANCE', label: 'Earthing Resistance (≤ 5.0 Ω)', unit: 'Ω', kind: 'num' },
  { code: 'INVERTER_FAULT_CODE', label: 'Inverter Fault Code (must be 0)', unit: '', kind: 'num' },
  { code: 'PV_STRING_VOC', label: 'PV String Voc', unit: 'V', kind: 'num' },
  { code: 'PV_STRING_ISC', label: 'PV String Isc', unit: 'A', kind: 'num' },
  { code: 'BATTERY_VOLTAGE', label: 'Battery Voltage', unit: 'V', kind: 'num' },
  { code: 'BATTERY_SOC', label: 'Battery SoC', unit: '%', kind: 'num' },
  { code: 'AC_OUTPUT_VOLTAGE', label: 'AC Output Voltage', unit: 'V', kind: 'num' },
  { code: 'AC_OUTPUT_FREQUENCY', label: 'AC Output Frequency', unit: 'Hz', kind: 'num' },
  { code: 'INSULATION_RESISTANCE', label: 'Insulation Resistance', unit: 'MΩ', kind: 'num' },
  { code: 'TAMPER_SEAL_SEALED', label: 'Lower Shroud Tamper Seal SEALED', unit: '', kind: 'bool' },
  { code: 'HEARTBEAT_HANDSHAKE', label: 'Edge Handshake Confirmed', unit: '', kind: 'bool' },
];

export default function FieldEngineerMobileApp() {
  const apiBase = process.env.EXPO_PUBLIC_API_URL || 'http://localhost:8090';

  const [customerRef, setCustomerRef] = useState('');
  const [customer, setCustomer] = useState<any>(null);
  const [installation, setInstallation] = useState<any>(null);
  const [lookupMsg, setLookupMsg] = useState<string | null>(null);

  const [engineerName, setEngineerName] = useState('');
  const [engineerSignature, setEngineerSignature] = useState('');
  const [engineerComment, setEngineerComment] = useState('');
  const [gpsLat, setGpsLat] = useState('');
  const [gpsLng, setGpsLng] = useState('');
  const [siteAddress, setSiteAddress] = useState('');

  const [assets, setAssets] = useState<AssetRow[]>([
    { kind: 'INVERTER', type: 'HYBRID', model: '', capacity_value: '', capacity_unit: 'kVA', serial: '' },
    { kind: 'PANEL', type: 'MONO_PERK', model: '', capacity_value: '', capacity_unit: 'W', serial: '', quantity: '' },
    { kind: 'BATTERY', type: 'LIFEPO4', model: '', capacity_value: '', capacity_unit: 'kWh', serial: '' },
  ]);
  const [testValues, setTestValues] = useState<Record<string, string>>({});
  const [testBools, setTestBools] = useState<Record<string, boolean>>({});
  const [photoSetup, setPhotoSetup] = useState('');
  const [photoExterior, setPhotoExterior] = useState('');
  const [result, setResult] = useState<any>(null);
  const [submitting, setSubmitting] = useState(false);

  const updateAsset = (index: number, field: keyof AssetRow, value: string) => {
    setAssets((prev) => prev.map((a, i) => (i === index ? { ...a, [field]: value } : a)));
  };

  const handleLookup = async () => {
    setLookupMsg(null);
    setCustomer(null);
    setInstallation(null);
    try {
      const res = await fetch(`${apiBase}/api/v1/field/customers/lookup?ref=${encodeURIComponent(customerRef.trim())}`);
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.message || 'Customer reference not found');
      setCustomer(data.customer || null);
      setInstallation(data.installation || null);
      if (data.customer) {
        setSiteAddress(data.customer.address || '');
        setGpsLat(String(data.customer.gps_lat || ''));
        setGpsLng(String(data.customer.gps_lng || ''));
      }
    } catch (e: any) {
      setLookupMsg(e.message || 'Lookup failed');
    }
  };

  const handleSubmit = async () => {
    if (!installation || !installation.id) {
      setLookupMsg('No scheduled installation found for this customer.');
      return;
    }
    setSubmitting(true);
    setResult(null);
    try {
      const payload = {
        engineer_name: engineerName,
        engineer_signature: engineerSignature,
        engineer_comment: engineerComment,
        gps_lat: parseFloat(gpsLat) || 0,
        gps_lng: parseFloat(gpsLng) || 0,
        site_address: siteAddress,
        installed_assets: assets
          .filter((a) => a.model || a.serial || a.capacity_value)
          .map((a) => ({
            kind: a.kind, type: a.type, model: a.model, brand: a.brand,
            capacity_value: parseFloat(a.capacity_value || '0') || 0, capacity_unit: a.capacity_unit,
            serial: a.serial, quantity: parseInt(a.quantity || '0', 10) || 0,
          })),
        tests: MANDATORY_TESTS.map((t) => ({
          code: t.code, label: t.label, unit: t.unit,
          measured_value: t.kind === 'num' ? parseFloat(testValues[t.code] || '0') || 0 : 0,
          measured_bool: t.kind === 'bool' ? !!testBools[t.code] : false,
        })),
        photos: [
          { photo_type: 'BATTERY_INVERTER_SETUP', photo_url: photoSetup },
          { photo_type: 'HOUSE_EXTERIOR', photo_url: photoExterior },
        ],
        idempotency_key: `FE-${installation.id}-${Date.now()}`,
      };
      const res = await fetch(`${apiBase}/api/v1/field/installations/${installation.id}/record`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
      const data = await res.json().catch(() => ({}));
      setResult(data);
      if (data.installation) setInstallation(data.installation);
    } catch (e: any) {
      setResult({ passed: false, message: e.message || 'Submit failed' });
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <SafeAreaView style={styles.container}>
      <ScrollView contentContainerStyle={styles.scroll}>
        <View style={styles.header}>
          <Text style={styles.badge}>COREN FIELD ENGINEERING SUITE</Text>
          <Text style={styles.title}>Installation Form</Text>
        </View>

        {/* 1. Customer lookup by reference */}
        <View style={styles.card}>
          <Text style={styles.sectionTitle}>1. Customer Reference Lookup</Text>
          <Text style={styles.label}>Customer Reference (e.g. KN-SKG-2026-000001)</Text>
          <View style={styles.row}>
            <TextInput style={[styles.input, { flex: 1 }]} value={customerRef} onChangeText={setCustomerRef} autoCapitalize="characters" placeholder="KN-SKG-2026-000001" placeholderTextColor="#64748b" />
            <TouchableOpacity style={styles.smallBtn} onPress={handleLookup}>
              <Text style={styles.smallBtnText}>Find</Text>
            </TouchableOpacity>
          </View>
          {lookupMsg && <Text style={styles.dangerText}>{lookupMsg}</Text>}
          {customer && (
            <View style={styles.infoBox}>
              <Text style={styles.infoTitle}>{customer.full_name}</Text>
              <Text style={styles.infoLine}>{customer.phone} · {customer.state_of_residence}</Text>
              <Text style={styles.infoLine}>{customer.address}</Text>
              <Text style={styles.infoLine}>Approved final price: ₦{((installation?.approved_price_kobo || 0) / 100).toLocaleString()}</Text>
            </View>
          )}
        </View>

        {customer && (
          <>
            {/* 2. Installed assets */}
            <View style={styles.card}>
              <Text style={styles.sectionTitle}>2. Installed Assets</Text>
              {assets.map((a, i) => (
                <View key={`${a.kind}-${i}`} style={styles.assetBlock}>
                  <Text style={styles.assetKind}>{a.kind}</Text>
                  <TextInput style={styles.input} placeholder="Type (e.g. HYBRID)" placeholderTextColor="#64748b" value={a.type} onChangeText={(v) => updateAsset(i, 'type', v)} />
                  <TextInput style={styles.input} placeholder="Model" placeholderTextColor="#64748b" value={a.model} onChangeText={(v) => updateAsset(i, 'model', v)} />
                  <View style={styles.row}>
                    <TextInput style={[styles.input, styles.half]} placeholder={`Capacity (${a.capacity_unit})`} placeholderTextColor="#64748b" keyboardType="numeric" value={a.capacity_value} onChangeText={(v) => updateAsset(i, 'capacity_value', v)} />
                    <TextInput style={[styles.input, styles.half]} placeholder="Serial" placeholderTextColor="#64748b" value={a.serial || ''} onChangeText={(v) => updateAsset(i, 'serial', v)} />
                  </View>
                </View>
              ))}
              <TouchableOpacity style={styles.ghostBtn} onPress={() => setAssets((p) => [...p, { kind: 'PROTECTION', type: 'DC_ISOLATOR', model: '', capacity_value: '', capacity_unit: 'A', serial: '' }])}>
                <Text style={styles.ghostBtnText}>+ Add Protection / Asset</Text>
              </TouchableOpacity>
            </View>

            {/* 3. Critical tests */}
            <View style={styles.card}>
              <Text style={styles.sectionTitle}>3. Critical Commissioning Tests</Text>
              {MANDATORY_TESTS.map((t) => (
                <View key={t.code}>
                  {t.kind === 'num' ? (
                    <>
                      <Text style={styles.label}>{t.label}</Text>
                      <TextInput
                        style={styles.input} keyboardType="numeric" placeholder={`Measured (${t.unit || ''})`} placeholderTextColor="#64748b"
                        value={testValues[t.code] || ''} onChangeText={(v) => setTestValues((p) => ({ ...p, [t.code]: v }))}
                      />
                    </>
                  ) : (
                    <TouchableOpacity style={styles.toggleRow} onPress={() => setTestBools((p) => ({ ...p, [t.code]: !p[t.code] }))}>
                      <Text style={styles.toggleLabel}>{t.label}</Text>
                      <Text style={[styles.toggleValue, testBools[t.code] ? styles.textSafe : styles.textDanger]}>
                        {testBools[t.code] ? 'CONFIRMED' : 'NOT CONFIRMED'}
                      </Text>
                    </TouchableOpacity>
                  )}
                </View>
              ))}
            </View>

            {/* 4. Mandatory photos */}
            <View style={styles.card}>
              <Text style={styles.sectionTitle}>4. Evidence Photos (2 required)</Text>
              <Text style={styles.label}>Photo 1 — Battery + Inverter setup (URL / upload URI)</Text>
              <TextInput style={styles.input} value={photoSetup} onChangeText={setPhotoSetup} placeholder="photo uri" placeholderTextColor="#64748b" />
              <Text style={styles.label}>Photo 2 — House exterior</Text>
              <TextInput style={styles.input} value={photoExterior} onChangeText={setPhotoExterior} placeholder="photo uri" placeholderTextColor="#64748b" />
            </View>

            {/* 5. Sign-off */}
            <View style={styles.card}>
              <Text style={styles.sectionTitle}>5. Engineer Sign-off</Text>
              <Text style={styles.label}>Engineer Name</Text>
              <TextInput style={styles.input} value={engineerName} onChangeText={setEngineerName} placeholder="Full name" placeholderTextColor="#64748b" />
              <Text style={styles.label}>E-Signature (sign / type signature)</Text>
              <TextInput style={styles.input} value={engineerSignature} onChangeText={setEngineerSignature} placeholder="Sign here" placeholderTextColor="#64748b" />
              <Text style={styles.label}>Engineer Comment</Text>
              <TextInput style={[styles.input, styles.multiline]} multiline value={engineerComment} onChangeText={setEngineerComment} placeholder="Notes after installation" placeholderTextColor="#64748b" />
              <Text style={styles.label}>GPS Latitude / Longitude</Text>
              <View style={styles.row}>
                <TextInput style={[styles.input, styles.half]} keyboardType="numeric" value={gpsLat} onChangeText={setGpsLat} placeholder="lat" placeholderTextColor="#64748b" />
                <TextInput style={[styles.input, styles.half]} keyboardType="numeric" value={gpsLng} onChangeText={setGpsLng} placeholder="lng" placeholderTextColor="#64748b" />
              </View>
              <Text style={styles.label}>Site Address</Text>
              <TextInput style={styles.input} value={siteAddress} onChangeText={setSiteAddress} placeholder="Address" placeholderTextColor="#64748b" />
            </View>

            <TouchableOpacity style={styles.primaryBtn} onPress={handleSubmit} disabled={submitting}>
              <Text style={styles.primaryBtnText}>{submitting ? 'Submitting…' : 'Submit Installation & Go Live'}</Text>
            </TouchableOpacity>

            {result && (
              <View style={[styles.resultBox, result.passed ? styles.resultOk : styles.resultFail]}>
                <Text style={styles.resultText}>
                  {result.passed
                    ? `✅ ${result.message || 'Installation completed. Customer dashboard is LIVE.'}`
                    : `❌ ${result.message || 'Rework required'}\n${(result.failure_reasons || []).join('\n')}`}
                </Text>
              </View>
            )}
          </>
        )}
      </ScrollView>
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  container: { flex: 1, backgroundColor: '#020617' },
  scroll: { padding: 16, gap: 16 },
  header: { gap: 4 },
  badge: { color: '#34d399', fontSize: 10, fontWeight: '700', letterSpacing: 1 },
  title: { color: '#f8fafc', fontSize: 18, fontWeight: '800' },
  card: { backgroundColor: '#0f172a', padding: 14, borderRadius: 14, borderColor: '#1e293b', borderWidth: 1, gap: 8 },
  sectionTitle: { color: '#ffffff', fontSize: 14, fontWeight: '700', marginBottom: 4 },
  label: { color: '#94a3b8', fontSize: 11, fontWeight: '600', marginTop: 4 },
  input: { backgroundColor: '#020617', color: '#f8fafc', borderColor: '#334155', borderWidth: 1, borderRadius: 10, paddingHorizontal: 12, paddingVertical: 8, fontSize: 13 },
  multiline: { minHeight: 60, textAlignVertical: 'top' },
  row: { flexDirection: 'row', gap: 10 },
  half: { flex: 1 },
  smallBtn: { backgroundColor: '#10b981', borderRadius: 10, paddingHorizontal: 16, justifyContent: 'center' },
  smallBtnText: { color: '#020617', fontWeight: '800' },
  ghostBtn: { borderColor: '#334155', borderWidth: 1, borderStyle: 'dashed', borderRadius: 10, paddingVertical: 10, alignItems: 'center' },
  ghostBtnText: { color: '#94a3b8', fontWeight: '700', fontSize: 12 },
  assetBlock: { borderColor: '#1e293b', borderWidth: 1, borderRadius: 10, padding: 10, gap: 6, marginBottom: 8 },
  assetKind: { color: '#22d3ee', fontSize: 11, fontWeight: '800', letterSpacing: 1 },
  infoBox: { backgroundColor: '#020617', borderRadius: 10, padding: 10, gap: 2, marginTop: 6 },
  infoTitle: { color: '#ffffff', fontWeight: '800' },
  infoLine: { color: '#94a3b8', fontSize: 12 },
  dangerText: { color: '#fb7185', fontSize: 12, marginTop: 4 },
  toggleRow: { flexDirection: 'row', justifyContent: 'space-between', paddingVertical: 8 },
  toggleLabel: { color: '#cbd5e1', fontSize: 12, flex: 1 },
  toggleValue: { fontSize: 12, fontWeight: '800' },
  textSafe: { color: '#34d399' },
  textDanger: { color: '#fb7185' },
  primaryBtn: { backgroundColor: '#10b981', paddingVertical: 14, borderRadius: 12, alignItems: 'center' },
  primaryBtnText: { color: '#020617', fontWeight: '800', fontSize: 14 },
  resultBox: { borderWidth: 1, padding: 12, borderRadius: 12 },
  resultOk: { backgroundColor: '#052e16', borderColor: '#10b981' },
  resultFail: { backgroundColor: '#450a0a', borderColor: '#f43f5e' },
  resultText: { color: '#e2e8f0', fontSize: 12, lineHeight: 18 },
});
