import { createWriteStream } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
import crypto from "node:crypto";
import { Readable, Transform } from "node:stream";
import { pipeline } from "node:stream/promises";

const MCP_BINARY_NAME = "deltascope-mcp";
const MULTICALL_TARGET_NAME = "deltascope";

async function runTar(args) {
  let stderr = "";
  const child = spawn("tar", args, { stdio: ["ignore", "pipe", "pipe"] });
  const exitCode = await new Promise((resolve, reject) => {
    child.on("error", reject);
    child.on("close", resolve);
    child.stderr.setEncoding("utf8").on("data", (chunk) => {
      stderr += chunk;
    });
    child.stdout?.resume();
  });

  if (exitCode !== 0) {
    throw new Error(`tar failed: ${stderr.trim()}`);
  }
}

async function createArchiveSourceStream(archiveResponse) {
  if (archiveResponse.body != null) {
    if (typeof archiveResponse.body.getReader === "function") {
      return Readable.fromWeb(archiveResponse.body);
    }
    if (
      archiveResponse.body instanceof Readable ||
      typeof archiveResponse.body.pipe === "function"
    ) {
      return archiveResponse.body;
    }
    if (typeof archiveResponse.body[Symbol.asyncIterator] === "function") {
      return Readable.from(archiveResponse.body);
    }
    throw new Error("unsupported archive response body stream");
  }

  if (typeof archiveResponse.arrayBuffer === "function") {
    const archiveBuffer = Buffer.from(await archiveResponse.arrayBuffer());
    return Readable.from([archiveBuffer], { objectMode: false });
  }

  throw new Error("archive response body is unavailable");
}

async function writeArchiveAndHash(archiveResponse, archivePath) {
  const hash = crypto.createHash("sha256");
  const hashTap = new Transform({
    transform(chunk, _encoding, callback) {
      hash.update(chunk);
      callback(null, chunk);
    }
  });
  const sourceStream = await createArchiveSourceStream(archiveResponse);
  await pipeline(sourceStream, hashTap, createWriteStream(archivePath));
  return hash.digest("hex");
}

function parseChecksums(text) {
  const map = new Map();
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line) {
      continue;
    }
    const match = line.match(/^([a-fA-F0-9]{64})\s+\*?(.+)$/);
    if (!match) {
      continue;
    }
    map.set(match[2].trim(), match[1].toLowerCase());
  }
  return map;
}

async function extractMcpBinary(archivePath, extractDir) {
  await runTar(["-xzf", archivePath, "-C", extractDir, MCP_BINARY_NAME]);
  const extractedMcpPath = path.join(extractDir, MCP_BINARY_NAME);
  const mcpStat = await fs.lstat(extractedMcpPath);

  if (mcpStat.isFile()) {
    return extractedMcpPath;
  }

  if (mcpStat.isSymbolicLink()) {
    const linkTarget = await fs.readlink(extractedMcpPath);
    if (linkTarget !== MULTICALL_TARGET_NAME) {
      throw new Error(
        `refusing to follow unexpected ${MCP_BINARY_NAME} symlink target: ${linkTarget}`
      );
    }

    await runTar(["-xzf", archivePath, "-C", extractDir, MULTICALL_TARGET_NAME]);
    const extractedTargetPath = path.join(extractDir, MULTICALL_TARGET_NAME);
    const targetStat = await fs.lstat(extractedTargetPath);
    if (!targetStat.isFile()) {
      throw new Error(
        `extracted ${MULTICALL_TARGET_NAME} target is not a regular file`
      );
    }
    return extractedTargetPath;
  }

  throw new Error(
    `extracted ${MCP_BINARY_NAME} is not a regular file or symlink`
  );
}

export async function downloadAndExtractBinary({
  archiveURL,
  checksumsURL,
  checksumsURLs = [],
  archiveName,
  destinationPath,
  fetchImpl = globalThis.fetch
}) {
  if (typeof fetchImpl !== "function") {
    throw new Error("fetch implementation is required");
  }

  const requestedChecksumsURLs = [
    ...checksumsURLs,
    ...(checksumsURL ? [checksumsURL] : [])
  ].filter(Boolean);
  const uniqueChecksumsURLs = [...new Set(requestedChecksumsURLs)];
  if (uniqueChecksumsURLs.length === 0) {
    throw new Error("at least one checksums URL is required");
  }

  const archiveResponse = await fetchImpl(archiveURL);

  if (!archiveResponse.ok) {
    await archiveResponse.body?.cancel?.().catch(() => {});
    throw new Error(`failed to download ${archiveURL}`);
  }

  const tempDir = await fs.mkdtemp(path.join(os.tmpdir(), "deltascope-mcp-archive-"));
  const archivePath = path.join(tempDir, "archive.tar.gz");
  const extractDir = path.join(tempDir, "extract");

  const resolveExpectedChecksum = async (actualChecksum) => {
    let lastError = new Error(`missing checksum for ${archiveName}`);
    for (const candidateURL of uniqueChecksumsURLs) {
      const checksumsResponse = await fetchImpl(candidateURL);
      if (!checksumsResponse.ok) {
        await checksumsResponse.body?.cancel?.().catch(() => {});
        lastError = new Error(`failed to download ${candidateURL}`);
        continue;
      }
      const checksums = parseChecksums(await checksumsResponse.text());
      const expectedChecksum = checksums.get(archiveName);
      if (!expectedChecksum) {
        lastError = new Error(`missing checksum for ${archiveName}`);
        continue;
      }
      if (actualChecksum !== expectedChecksum) {
        throw new Error(`checksum mismatch for ${archiveName}`);
      }
      return expectedChecksum;
    }
    throw lastError;
  };

  try {
    const actualChecksum = await writeArchiveAndHash(archiveResponse, archivePath);
    const expectedChecksum = await resolveExpectedChecksum(actualChecksum);
    await fs.mkdir(extractDir, { recursive: true });
    const sourceBinaryPath = await extractMcpBinary(archivePath, extractDir);
    await fs.mkdir(path.dirname(destinationPath), { recursive: true });
    const tempBinaryPath = `${destinationPath}.tmp-${process.pid}`;
    try {
      await fs.copyFile(sourceBinaryPath, tempBinaryPath);
      await fs.chmod(tempBinaryPath, 0o755);
    } catch (error) {
      await fs.rm(tempBinaryPath, { force: true });
      throw error;
    }
    return {
      binaryPath: tempBinaryPath,
      archiveChecksum: expectedChecksum
    };
  } finally {
    await fs.rm(tempDir, { recursive: true, force: true });
  }
}
