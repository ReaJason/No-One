package hooks

import (
	"fmt"
	"strings"
)

const dotnetBootstrapTemplate = `const int StageHead = 56;
const int RawMax = 262144;
const int PartMax = 64;
const int ActiveMax = 4;
const int RuntimeFlags = %RUNTIME_FLAGS%;
private sealed class Frame {
public int Mode, Flags;
public byte[] Worker, Nonce, Trace, Text;
}
private sealed class Transfer {
public byte[] Digest;
public byte[][] Parts;
public int Size;
public bool Gzip;
public DateTime Touched;
}
static readonly object Sync = new object();
static readonly Dictionary<string, Transfer> Transfers = new Dictionary<string, Transfer>(StringComparer.Ordinal);
static readonly byte[][] Seen = new byte[256][];
static int SeenAt;
static byte[] Psk, Site, Root, Magic, CipherIn, MacIn, CipherOut, MacOut, BootID;
static volatile object Connector;
%CONNECTOR_CONTEXT%
static int Now() {
return (int)(DateTime.UtcNow - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds;
}
static byte[] Mac(byte[] key, byte[] data) { return Mac(key, data, 0, data.Length); }
static byte[] Mac(byte[] key, byte[] data, int offset, int length) {
using (HMACSHA256 hmac = new HMACSHA256(key)) return hmac.ComputeHash(data, offset, length);
}
static byte[] Hash(byte[] data) {
using (SHA256 sha = SHA256.Create()) return sha.ComputeHash(data);
}
static bool Equal(byte[] left, byte[] right) {
if (left == null || right == null || left.Length != right.Length) return false;
int delta = 0;
for (int index = 0; index < left.Length; index++) delta |= left[index] ^ right[index];
return delta == 0;
}
static bool Match(byte[] source, int offset, byte[] expected) {
return Equal(Slice(source, offset, expected.Length), expected);
}
static int ReadBE(byte[] data, int offset) {
return (data[offset] << 24) | (data[offset + 1] << 16) | (data[offset + 2] << 8) | data[offset + 3];
}
static int ReadLE(byte[] data, int offset) {
return data[offset] | (data[offset + 1] << 8) | (data[offset + 2] << 16) | (data[offset + 3] << 24);
}
static void PutBE(byte[] data, int offset, int value) {
data[offset] = (byte)(value >> 24);
data[offset + 1] = (byte)(value >> 16);
data[offset + 2] = (byte)(value >> 8);
data[offset + 3] = (byte)value;
}
static void PutLE(byte[] data, int offset, uint value) {
data[offset] = (byte)value;
data[offset + 1] = (byte)(value >> 8);
data[offset + 2] = (byte)(value >> 16);
data[offset + 3] = (byte)(value >> 24);
}
static byte[] Join(byte[] left, byte[] right) {
byte[] result = new byte[left.Length + right.Length];
Copy(left, 0, result, 0, left.Length);
Copy(right, 0, result, left.Length, right.Length);
return result;
}
static uint Rotate(uint value, int count) { return (value << count) | (value >> (32 - count)); }
static void Round(uint[] state, int first, int second, int third, int fourth) {
unchecked {
state[first] += state[second];
state[fourth] = Rotate(state[fourth] ^ state[first], 16);
state[third] += state[fourth];
state[second] = Rotate(state[second] ^ state[third], 12);
state[first] += state[second];
state[fourth] = Rotate(state[fourth] ^ state[first], 8);
state[third] += state[fourth];
state[second] = Rotate(state[second] ^ state[third], 7);
}
}
static byte[] ChaCha20Xor(byte[] key, uint counter, byte[] nonce, byte[] source, int offset, int length) {
uint[] state = new uint[16]{0x61707865, 0x3320646e, 0x79622d32, 0x6b206574, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0};
for (int index = 0; index < 8; index++) state[index + 4] = (uint)ReadLE(key, index * 4);
state[13] = (uint)ReadLE(nonce, 0);
state[14] = (uint)ReadLE(nonce, 4);
state[15] = (uint)ReadLE(nonce, 8);
byte[] block = new byte[64], output = new byte[length];
for (int position = 0; position < length; position += 64) {
state[12] = counter++;
uint[] working = (uint[])state.Clone();
for (int round = 0; round < 10; round++) {
Round(working, 0, 4, 8, 12); Round(working, 1, 5, 9, 13);
Round(working, 2, 6, 10, 14); Round(working, 3, 7, 11, 15);
Round(working, 0, 5, 10, 15); Round(working, 1, 6, 11, 12);
Round(working, 2, 7, 8, 13); Round(working, 3, 4, 9, 14);
}
unchecked {
for (int index = 0; index < 16; index++) PutLE(block, index * 4, working[index] + state[index]);
}
int count = Math.Min(64, length - position);
for (int index = 0; index < count; index++) output[position + index] = (byte)(source[offset + position + index] ^ block[index]);
}
return output;
}
static void Init() {
if (Root != null) return;
lock (Sync) {
if (Root != null) return;
Psk = DecodeCarrier(Bytes(Secret), "hex");
Site = DecodeCarrier(Bytes(SiteID), "hex");
if (Psk == null || Psk.Length != 32 || Site == null || Site.Length != 12) throw new InvalidOperationException("invalid bootstrap identity");
Root = Mac(Site, Psk);
Magic = Slice(Mac(Root, ASCII("nnep2/magic\u0001")), 0, 2);
CipherIn = Mac(Root, ASCII("nnep2/c2e/enc\u0001"));
MacIn = Mac(Root, ASCII("nnep2/c2e/mac\u0001"));
CipherOut = Mac(Root, ASCII("nnep2/e2c/enc\u0001"));
MacOut = Mac(Root, ASCII("nnep2/e2c/mac\u0001"));
BootID = new byte[8];
using (RandomNumberGenerator random = RandomNumberGenerator.Create()) random.GetBytes(BootID);
}
}
static bool Fresh(byte[] nonce) {
lock (Sync) {
for (int index = 0; index < Seen.Length; index++) if (Equal(Seen[index], nonce)) return false;
Seen[SeenAt] = Slice(nonce, 0, nonce.Length);
SeenAt = (SeenAt + 1) & 255;
return true;
}
}
static Frame Open(byte[] wire) {
if (wire == null || wire.Length < FrameMin || wire.Length > WireMax) return null;
Init();
if (!Match(wire, 0, Magic) || (wire[2] >> 4) != 2 || (wire[2] & 15) > 7 || (wire[3] & 1) != 0 || !Match(wire, 4, Site)) return null;
int length = ReadBE(wire, 52);
if (length < 0 || length > 1048576 || length != wire.Length - FrameMin || ReadBE(wire, 48) != 0) return null;
long skew = (long)Now() - (ReadBE(wire, 20) & 0xffffffffL);
if (skew < -120 || skew > 120) return null;
if (!Equal(Slice(Mac(MacIn, wire, 0, wire.Length - 16), 0, 16), Slice(wire, wire.Length - 16, 16))) return null;
byte[] nonce = Slice(wire, 20, 12);
if (!Fresh(nonce)) return null;
return new Frame {
Mode = wire[2] & 15,
Flags = wire[3],
Worker = Slice(wire, 16, 4),
Nonce = nonce,
Trace = Slice(wire, 32, 16),
Text = ChaCha20Xor(CipherIn, 1, nonce, wire, 56, length)
};
}
static byte[] Seal(Frame request, int mode, int flags, byte[] plain) {
byte[] nonce = new byte[12];
using (RandomNumberGenerator random = RandomNumberGenerator.Create()) random.GetBytes(nonce);
PutBE(nonce, 0, Now());
byte[] header = new byte[56];
Copy(Magic, 0, header, 0, 2);
header[2] = (byte)(0x20 | mode);
header[3] = (byte)flags;
Copy(Site, 0, header, 4, 12);
Copy(request.Worker, 0, header, 16, 4);
Copy(nonce, 0, header, 20, 12);
Copy(request.Trace, 0, header, 32, 16);
PutBE(header, 52, plain.Length);
byte[] body = Join(header, ChaCha20Xor(CipherOut, 1, nonce, plain, 0, plain.Length));
return Join(body, Slice(Mac(MacOut, body), 0, 16));
}
static byte[] Error(Frame request, string code) {
return Seal(request, 0, 0x31, Join(new byte[]{78, 78, 66, 83, 1, 255}, Bytes(code)));
}
static byte[] Ack(Frame request, byte[] plain) { return Seal(request, 0, 0x21, plain); }
static byte[] Challenge(Frame request) {
byte[] plain = new byte[24];
Copy(ASCII("NNBS\u0001"), 0, plain, 0, 5);
plain[5] = 2;
plain[6] = 5;
PutBE(plain, 8, RuntimeFlags);
PutBE(plain, 12, RawMax);
Copy(BootID, 0, plain, 16, 8);
return Seal(request, request.Mode, 0x31, plain);
}
static byte[] Unpack(byte[] payload, bool gzip, byte[] digest) {
byte[] raw = payload;
if (gzip) {
using (GZipStream input = new GZipStream(new MemoryStream(payload, false), CompressionMode.Decompress))
using (MemoryStream output = new MemoryStream()) {
byte[] buffer = new byte[8192];
int count;
while ((count = input.Read(buffer, 0, buffer.Length)) > 0) {
if (output.Length + count > RawMax) return null;
output.Write(buffer, 0, count);
}
raw = output.ToArray();
}
}
return raw.Length > 0 && raw.Length <= RawMax && Equal(Hash(raw), digest) ? raw : null;
}
static object Create(byte[] raw) {
%CREATE_CONNECTOR%
}
static byte[] Invoke(object connector, byte[] wire) {
byte[][] holder = new byte[1][];
return connector.Equals(new object[]{wire, holder, Now()}) ? holder[0] : null;
}
static byte[] Inline(Frame request, byte[] payload, int bundleLength, bool gzip, byte[] digest) {
if (payload.Length < 4 + FrameMin) return Error(request, "chunk_invalid");
int length = ReadBE(payload, 0);
if (length != bundleLength || length < 1 || length > payload.Length - 4 - FrameMin) return Error(request, "chunk_invalid");
int businessLength = payload.Length - 4 - length;
if (businessLength > 72 + 1048576) return Error(request, "chunk_invalid");
lock (Sync) {
object previous = Connector;
try {
byte[] raw = Unpack(Slice(payload, 4, length), gzip, digest);
if (raw == null) return Error(request, "digest_mismatch");
Connector = Create(raw);
byte[] response = Invoke(Connector, Slice(payload, 4 + length, businessLength));
return response ?? Error(request, "load_failed");
}
catch { return Error(request, "load_failed"); }
finally {
Connector = previous;
%RELEASE_CONNECTOR%
}
}
}
static byte[] StageChunk(Frame request, byte[] id, byte[] digest, int index, int count, int size, bool gzip, byte[] payload) {
lock (Sync) {
if (Connector != null) return Ack(request, new byte[]{78, 78, 66, 83, 1, 1, 0, 0});
DateTime now = DateTime.UtcNow;
List<string> expired = new List<string>();
foreach (KeyValuePair<string, Transfer> entry in Transfers) {
if ((now - entry.Value.Touched).TotalSeconds > 60) expired.Add(entry.Key);
}
for (int item = 0; item < expired.Count; item++) Transfers.Remove(expired[item]);
string key = Convert.ToBase64String(id);
Transfer transfer;
if (!Transfers.TryGetValue(key, out transfer)) {
if (Transfers.Count >= ActiveMax) return Error(request, "chunk_invalid");
transfer = new Transfer { Digest = Slice(digest, 0, 32), Parts = new byte[count][], Size = size, Gzip = gzip, Touched = now };
Transfers.Add(key, transfer);
}
if (!Equal(transfer.Digest, digest) || transfer.Parts.Length != count || transfer.Size != size || transfer.Gzip != gzip || transfer.Parts[index] != null) {
Transfers.Remove(key);
return Error(request, "chunk_invalid");
}
transfer.Parts[index] = payload;
transfer.Touched = now;
for (int next = 0; next < count; next++) {
if (transfer.Parts[next] != null) continue;
byte[] pending = new byte[]{78, 78, 66, 83, 1, 0, 0, 0};
pending[6] = (byte)(next >> 8);
pending[7] = (byte)next;
return Ack(request, pending);
}
Transfers.Remove(key);
try {
using (MemoryStream input = new MemoryStream(size)) {
int total = 0;
for (int part = 0; part < count; part++) {
input.Write(transfer.Parts[part], 0, transfer.Parts[part].Length);
total += transfer.Parts[part].Length;
}
if (total != size) return Error(request, "chunk_invalid");
byte[] raw = Unpack(input.ToArray(), gzip, digest);
if (raw == null) return Error(request, "digest_mismatch");
object created = Create(raw);
%STORE_CONNECTOR%
Connector = created;
return Ack(request, new byte[]{78, 78, 66, 83, 1, 1, 0, 0});
}
}
catch { return Error(request, "load_failed"); }
}
}
static byte[] ProcessFrame(byte[] wire) {
if (wire == null || wire.Length < FrameMin) return null;
object active = Connector;
if (active != null && (wire[3] & 0x20) == 0) return Invoke(active, wire);
Frame request = Open(wire);
if (request == null) return null;
if ((request.Flags & 0x20) == 0) return Challenge(request);
if ((request.Flags & 0x21) != 0x20 || request.Mode != 0) return null;
byte[] plain = request.Text;
if (plain.Length <= StageHead || !Match(plain, 0, ASCII("NNBS\u0001"))) return Error(request, "chunk_invalid");
int operation = plain[5], gzip = plain[6], metadata = plain[7];
int index = (plain[16] << 8) | plain[17], count = (plain[18] << 8) | plain[19], size = ReadBE(plain, 20);
if ((operation != 1 && operation != 2) || gzip > 1 || metadata != 0 || index >= count || (operation == 2 && index != 0) || count < 1 || count > PartMax || size < 1 || size > RawMax) {
return Error(request, "chunk_invalid");
}
byte[] digest = Slice(plain, 24, 32), payload = Slice(plain, StageHead, plain.Length - StageHead);
if (payload.Length > size && operation == 1) return Error(request, "chunk_invalid");
if (operation == 2) return count == 1 ? Inline(request, payload, size, gzip == 1, digest) : Error(request, "chunk_invalid");
return StageChunk(request, Slice(plain, 8, 8), digest, index, count, size, gzip == 1, payload);
}
`

func dotnetBootstrapTemplateFor(runtimeFlags int, connectorContext, createConnector, storeConnector, releaseConnector string) string {
	replacements := strings.NewReplacer(
		"%RUNTIME_FLAGS%", fmt.Sprintf("%d", runtimeFlags),
		"%CONNECTOR_CONTEXT%", connectorContext,
		"%CREATE_CONNECTOR%", createConnector,
		"%STORE_CONNECTOR%", storeConnector,
		"%RELEASE_CONNECTOR%", releaseConnector,
	)
	return replacements.Replace(dotnetBootstrapTemplate)
}

const dotnetCoreHostTemplate = `internal static class StreamHost{
static readonly object BridgeLock=new object();static volatile object _streamBridge;static AssemblyLoadContext _bridgeContext;
internal static bool IsStream(HttpContext context){
object bridge=_streamBridge;return bridge!=null&&bridge.Equals(new object[]{"is_stream",context});
}
internal static async Task<bool>HandleStream(HttpContext context,Func<Task>next){
object bridge=_streamBridge;if (bridge==null)return false;var taskOut=new Task[1];if (!bridge.Equals(new object[]{"handle_async",context,next,taskOut})||taskOut[0]==null)return false;await taskOut[0];return true;
}
internal static async Task<bool>HandleDuplex(HttpContext c,byte[]w,byte[][]a){
object b=_streamBridge;if(b==null)return false;var t=new Task[1];if(!b.Equals(new object[]{"handle_duplex",w,c,DuplexFormat(),a,t})||t[0]==null)return false;await t[0];return true;
}
static bool InstallBridge(string className,byte[]payload,object connector){
lock (BridgeLock){
if (_streamBridge!=null)return false;AssemblyLoadContext context=new AssemblyLoadContext("noone-stream-bridge",isCollectible:true);
try {
using var input=new MemoryStream(payload,writable:false);Assembly assembly=context.LoadFromStream(input);object bridge=Activator.CreateInstance(assembly.GetType(string.IsNullOrEmpty(className)?"NoOneDotNetCoreStreamBridge":className,true));if (!bridge.Equals(new object[]{"init",connector}))throw new InvalidOperationException("stream bridge initialization failed");_bridgeContext=context;_streamBridge=bridge;return true;
}
catch {context.Unload();throw;}
}
}
internal static void Uninstall(){
lock (BridgeLock){
object bridge=_streamBridge;AssemblyLoadContext context=_bridgeContext;_streamBridge=null;_bridgeContext=null;if (bridge!=null)bridge.Equals(new object[]{"shutdown"});context?.Unload();
}
}
internal sealed class HostHook{
public override bool Equals(object value){
if (!(value is object[]args)||args.Length==0)return false;if (args[0]as string=="install_bridge"&&args.Length==4)return InstallBridge(args[1]as string,args[2]as byte[],args[3]);
if (args[0]as string=="uninstall_bridge"){Uninstall();return true;}return false;
}
public override int GetHashCode(){return 0;}
}
}
`
const dotnetAshxHostTemplate = `static volatile object _streamBridge;
static object Adapter(HttpContext context){
object bridge=_streamBridge;if (bridge==null)return null;
Type adapterType=bridge.GetType().GetNestedType("HostAdapter");
return Activator.CreateInstance(adapterType,new object[]{context});
}
static bool HandleDuplex(byte[]wire,byte[][]ack){
object bridge=_streamBridge;object adapter=Adapter(HttpContext.Current);
return bridge!=null&&adapter!=null&&bridge.Equals(new object[]{"handle_duplex",wire,adapter,DuplexFormat(),ack});
}
static object[] DuplexFormat(){return new object[]{Output,Encode,Prefix,Suffix,Headers,Status};}
static void WriteResponse(HttpContext context,byte[]outWire)
{
byte[]enc=EncodeCarrier(outWire,Encode);
context.Response.Clear();
if (enc==null||((Output=="header"||Output=="cookie")&&enc.Length>CarrierMax)){context.Response.StatusCode=500;return;}
context.Response.StatusCode=Status;
if (!HasCache)context.Response.AppendHeader("Cache-Control","no-store");
for (int i=0;i+1<Headers.Length;i+=2)context.Response.AppendHeader(Headers[i],Headers[i+1]);
if (ResponseType.Length>0)context.Response.ContentType=ResponseType;
if (Output=="header")context.Response.AppendHeader(OutputField,Encoding.UTF8.GetString(enc));
else if (Output=="cookie")context.Response.AppendHeader("Set-Cookie",OutputField+"="+Encoding.UTF8.GetString(enc)+"; Path=/; HttpOnly");
else
{
byte[]body=Respond(enc);
context.Response.AddHeader("Content-Length",body.Length.ToString());
if (body.Length>0)context.Response.OutputStream.Write(body,0,body.Length);
}
}
static void WriteFallback(HttpContext context){
context.Response.Clear();context.Response.StatusCode=FallbackStatus;if (FallbackType.Length>0)context.Response.ContentType=FallbackType;context.Response.Write(FallbackBody);
}
internal sealed class HostHook{
public override bool Equals(object value){
object[]args=value as object[];if (args==null||args.Length==0)return false;if (args[0]as string=="install_ashx_bridge"&&args.Length==2){
object active=Connector;if (_streamBridge!=null||active==null||!(args[1]is Type))return false;object bridge=Activator.CreateInstance((Type)args[1]);if (!bridge.Equals(new object[]{"init",active}))return false;_streamBridge=bridge;return true;
}
if (args[0]as string=="uninstall_bridge"){
object bridge=_streamBridge;_streamBridge=null;if (bridge!=null)bridge.Equals(new object[]{"shutdown"});return true;
}
return false;
}
public override int GetHashCode(){return 0;}
}
`
