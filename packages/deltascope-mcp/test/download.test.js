import test from "node:test";
import assert from "node:assert/strict";
import { constants as fsConstants } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import crypto from "node:crypto";

import { downloadAndExtractBinary } from "../lib/download.js";

function createChunkedWebStream(buffer, chunkSize = 256) {
  return new ReadableStream({
    start(controller) {
      for (let offset = 0; offset < buffer.length; offset += chunkSize) {
        controller.enqueue(new Uint8Array(buffer.subarray(offset, offset + chunkSize)));
      }
      controller.close();
    }
  });
}

async function createTarArchive(tempDir, archiveName, populateFixture, members) {
  const fixtureDir = path.join(tempDir, `fixture-${crypto.randomUUID()}`);
  const archivePath = path.join(tempDir, archiveName);
  await fs.mkdir(fixtureDir, { recursive: true });
  await populateFixture(fixtureDir);

  const tarResult = spawnSync("tar", ["-czf", archivePath, "-C", fixtureDir, ...members], {
    stdio: "pipe"
  });
  assert.equal(tarResult.status, 0, tarResult.stderr.toString());

  const archiveBuffer = await fs.readFile(archivePath);
  const archiveSha = crypto.createHash("sha256").update(archiveBuffer).digest("hex");
  return { archivePath, archiveBuffer, archiveSha };
}

async function findRealTar() {
  const pathEntries = (process.env.PATH ?? "").split(path.delimiter).filter(Boolean);
  for (const dir of pathEntries) {
    const candidate = path.join(dir, "tar");
    try {
      await fs.access(candidate, fsConstants.X_OK);
      return candidate;
    } catch {
      continue;
    }
  }
  throw new Error("unable to locate tar executable in PATH");
}

async function installTarSpy(t, baseDir) {
  const realTar = await findRealTar();
  const shimDir = path.join(baseDir, "tar-shim-bin");
  const logPath = path.join(baseDir, "tar-spy-log.jsonl");
  const runnerScriptPath = path.join(shimDir, "tar-spy.mjs");
  const wrapperPath = path.join(shimDir, "tar");
  await fs.mkdir(shimDir, { recursive: true });

  await fs.writeFile(
    runnerScriptPath,
    `import fs from "node:fs";
import { spawnSync } from "node:child_process";

const realTar = ${JSON.stringify(realTar)};
const logPath = ${JSON.stringify(logPath)};
const args = process.argv.slice(2);
const result = spawnSync(realTar, args, { stdio: "inherit" });
const cIndex = args.indexOf("-C");
const extractDir = cIndex >= 0 ? args[cIndex + 1] : null;
const entries = result.status === 0 && extractDir && fs.existsSync(extractDir)
  ? fs.readdirSync(extractDir).sort()
  : null;
fs.appendFileSync(logPath, JSON.stringify({ args, status: result.status, entries }) + "\\n");
process.exit(result.status ?? 1);
`,
    { mode: 0o755 }
  );

  await fs.writeFile(
    wrapperPath,
    `#!/bin/sh
exec ${JSON.stringify(process.execPath)} ${JSON.stringify(runnerScriptPath)} "$@"
`,
    { mode: 0o755 }
  );

  const originalPath = process.env.PATH;
  t.after(() => {
    process.env.PATH = originalPath;
  });
  process.env.PATH = `${shimDir}${path.delimiter}${originalPath ?? ""}`;

  return async () => {
    try {
      const content = await fs.readFile(logPath, "utf8");
      return content
        .trim()
        .split("\n")
        .filter(Boolean)
        .map((line) => JSON.parse(line));
    } catch (error) {
      if (error && error.code === "ENOENT") {
        return [];
      }
      throw error;
    }
  };
}

async function setupIsolatedDirs(t, prefix) {
  const testRoot = await fs.mkdtemp(path.join(os.tmpdir(), prefix));
  t.after(() => fs.rm(testRoot, { recursive: true, force: true }));
  const fakeTmpDir = path.join(testRoot, "tmp");
  const cacheDir = path.join(testRoot, "cache");
  await fs.mkdir(fakeTmpDir, { recursive: true });
  await fs.mkdir(cacheDir, { recursive: true });
  t.mock.method(os, "tmpdir", () => fakeTmpDir);
  return { testRoot, fakeTmpDir, cacheDir, destinationPath: path.join(cacheDir, "deltascope-mcp") };
}

test("downloadAndExtractBinary downloads a release archive and extracts deltascope-mcp", async () => {
  const tempDir = await fs.mkdtemp(path.join(os.tmpdir(), "deltascope-mcp-download-"));
  const fixtureDir = path.join(tempDir, "fixture");
  const archivePath = path.join(tempDir, "deltascope_0.7.0_linux_amd64.tar.gz");
  const destinationPath = path.join(tempDir, "cache", "deltascope-mcp");
  await fs.mkdir(fixtureDir, { recursive: true });
  await fs.writeFile(path.join(fixtureDir, "deltascope-mcp"), "#!/bin/sh\necho launcher-ok\n", { mode: 0o755 });

  const tarResult = spawnSync("tar", ["-czf", archivePath, "-C", fixtureDir, "deltascope-mcp"], {
    stdio: "pipe"
  });
  assert.equal(tarResult.status, 0, tarResult.stderr.toString());

  const archiveBuffer = await fs.readFile(archivePath);
  const archiveSha = crypto.createHash("sha256").update(archiveBuffer).digest("hex");
  const extractedPath = await downloadAndExtractBinary({
    archiveURL: "https://example.com/deltascope_0.7.0_linux_amd64.tar.gz",
    checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v0.7.0/deltascope_0.7.0_checksums.txt",
    archiveName: "deltascope_0.7.0_linux_amd64.tar.gz",
    destinationPath,
    fetchImpl: async (url) => {
      if (url.endsWith(".tar.gz")) {
        return {
          ok: true,
          arrayBuffer: async () => archiveBuffer
        };
      }
      return {
        ok: true,
        text: async () => `${archiveSha}  deltascope_0.7.0_linux_amd64.tar.gz\n`
      };
    }
  });

  assert.equal(extractedPath.binaryPath.endsWith(".tmp-" + process.pid), true);
  assert.equal(extractedPath.archiveChecksum, archiveSha);
  assert.equal(await fs.readFile(extractedPath.binaryPath, "utf8"), "#!/bin/sh\necho launcher-ok\n");
});

test("downloadAndExtractBinary removes the temporary archive when tar cannot spawn", async (t) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), "deltascope-mcp-no-tar-"));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  t.mock.method(os, "tmpdir", () => dir);
  const originalPath = process.env.PATH;
  t.after(() => { process.env.PATH = originalPath; });
  process.env.PATH = dir;
  const sha = crypto.createHash("sha256").update("archive").digest("hex");
  await assert.rejects(downloadAndExtractBinary({
    archiveURL: "archive.tar.gz",
    archiveName: "archive.tar.gz",
    checksumsURL: "checksums.txt",
    destinationPath: path.join(dir, "deltascope-mcp"),
    fetchImpl: async (url) => new Response(url === "checksums.txt" ? `${sha}  archive.tar.gz` : "archive")
  }), { code: "ENOENT", syscall: "spawn tar" });
  assert.deepEqual(await fs.readdir(dir), []);
});

test("downloadAndExtractBinary rejects checksum mismatches", async () => {
  const tempDir = await fs.mkdtemp(path.join(os.tmpdir(), "deltascope-mcp-download-"));
  const fixtureDir = path.join(tempDir, "fixture");
  const archivePath = path.join(tempDir, "deltascope_0.7.0_linux_amd64.tar.gz");
  await fs.mkdir(fixtureDir, { recursive: true });
  await fs.writeFile(path.join(fixtureDir, "deltascope-mcp"), "#!/bin/sh\necho launcher-ok\n", { mode: 0o755 });

  const tarResult = spawnSync("tar", ["-czf", archivePath, "-C", fixtureDir, "deltascope-mcp"], {
    stdio: "pipe"
  });
  assert.equal(tarResult.status, 0, tarResult.stderr.toString());

  const archiveBuffer = await fs.readFile(archivePath);
  await assert.rejects(
    () =>
      downloadAndExtractBinary({
        archiveURL: "https://example.com/deltascope_0.7.0_linux_amd64.tar.gz",
        checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v0.7.0/deltascope_0.7.0_checksums.txt",
        archiveName: "deltascope_0.7.0_linux_amd64.tar.gz",
        destinationPath: path.join(tempDir, "cache", "deltascope-mcp"),
        fetchImpl: async (url) => {
          if (url.endsWith(".tar.gz")) {
            return {
              ok: true,
              arrayBuffer: async () => archiveBuffer
            };
          }
          return {
            ok: true,
            text: async () => `${"0".repeat(64)}  deltascope_0.7.0_linux_amd64.tar.gz\n`
          };
        }
      }),
    /checksum mismatch/i
  );
});

test("downloadAndExtractBinary falls back from platform checksums to the generic checksums file", async () => {
  const tempDir = await fs.mkdtemp(path.join(os.tmpdir(), "deltascope-mcp-download-"));
  const fixtureDir = path.join(tempDir, "fixture");
  const archivePath = path.join(tempDir, "deltascope_0.17.0_darwin_arm64.tar.gz");
  const destinationPath = path.join(tempDir, "cache", "deltascope-mcp");
  await fs.mkdir(fixtureDir, { recursive: true });
  await fs.writeFile(path.join(fixtureDir, "deltascope-mcp"), "#!/bin/sh\necho launcher-ok\n", { mode: 0o755 });

  const tarResult = spawnSync("tar", ["-czf", archivePath, "-C", fixtureDir, "deltascope-mcp"], {
    stdio: "pipe"
  });
  assert.equal(tarResult.status, 0, tarResult.stderr.toString());

  const archiveBuffer = await fs.readFile(archivePath);
  const archiveSha = crypto.createHash("sha256").update(archiveBuffer).digest("hex");
  const fetchedURLs = [];
  const extractedPath = await downloadAndExtractBinary({
    archiveURL: "https://example.com/deltascope_0.17.0_darwin_arm64.tar.gz",
    checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v0.17.0/deltascope_0.17.0_darwin_arm64_checksums.txt",
    checksumsURLs: [
      "https://github.com/Fanduzi/DeltaScope/releases/download/v0.17.0/deltascope_0.17.0_darwin_arm64_checksums.txt",
      "https://github.com/Fanduzi/DeltaScope/releases/download/v0.17.0/deltascope_0.17.0_checksums.txt"
    ],
    archiveName: "deltascope_0.17.0_darwin_arm64.tar.gz",
    destinationPath,
    fetchImpl: async (url) => {
      fetchedURLs.push(url);
      if (url.endsWith(".tar.gz")) {
        return {
          ok: true,
          arrayBuffer: async () => archiveBuffer
        };
      }
      if (url.endsWith("_darwin_arm64_checksums.txt")) {
        return {
          ok: false,
          text: async () => ""
        };
      }
      return {
        ok: true,
        text: async () => `${archiveSha}  deltascope_0.17.0_darwin_arm64.tar.gz\n`
      };
    }
  });

  assert.equal(extractedPath.archiveChecksum, archiveSha);
  assert.deepEqual(fetchedURLs.slice(1), [
    "https://github.com/Fanduzi/DeltaScope/releases/download/v0.17.0/deltascope_0.17.0_darwin_arm64_checksums.txt",
    "https://github.com/Fanduzi/DeltaScope/releases/download/v0.17.0/deltascope_0.17.0_checksums.txt"
  ]);
});

test("downloadAndExtractBinary streams a Web ReadableStream archive and verifies SHA-256 without arrayBuffer()", async (t) => {
  const { testRoot, fakeTmpDir, destinationPath } = await setupIsolatedDirs(
    t,
    "deltascope-mcp-stream-ok-"
  );
  const archiveName = "deltascope_1.2.1_linux_amd64.tar.gz";
  const { archiveBuffer, archiveSha } = await createTarArchive(
    testRoot,
    archiveName,
    async (fixtureDir) => {
      await fs.writeFile(
        path.join(fixtureDir, "deltascope-mcp"),
        "#!/bin/sh\necho streamed-ok\n",
        { mode: 0o755 }
      );
    },
    ["deltascope-mcp"]
  );

  const fetchedURLs = [];
  const extracted = await downloadAndExtractBinary({
    archiveURL: `https://example.com/${archiveName}`,
    checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.2.1/deltascope_1.2.1_checksums.txt",
    archiveName,
    destinationPath,
    fetchImpl: async (url) => {
      fetchedURLs.push(url);
      if (url.endsWith(".tar.gz")) {
        return {
          ok: true,
          body: createChunkedWebStream(archiveBuffer, 128),
          arrayBuffer: async () => {
            throw new Error("arrayBuffer() must not be called when body stream is present");
          }
        };
      }
      return new Response(`${archiveSha}  ${archiveName}\n`, { status: 200 });
    }
  });

  assert.deepEqual(fetchedURLs, [
    `https://example.com/${archiveName}`,
    "https://github.com/Fanduzi/DeltaScope/releases/download/v1.2.1/deltascope_1.2.1_checksums.txt"
  ]);
  assert.equal(extracted.archiveChecksum, archiveSha);
  assert.equal(extracted.binaryPath, `${destinationPath}.tmp-${process.pid}`);
  assert.equal(await fs.readFile(extracted.binaryPath, "utf8"), "#!/bin/sh\necho streamed-ok\n");
  const stat = await fs.lstat(extracted.binaryPath);
  assert.equal(stat.isFile(), true);
  assert.equal((stat.mode & 0o755) === 0o755, true);
  assert.deepEqual(await fs.readdir(fakeTmpDir), []);
});

test("downloadAndExtractBinary rejects Web ReadableStream checksum mismatch without invoking tar or leaving residue", async (t) => {
  const { testRoot, fakeTmpDir, cacheDir, destinationPath } = await setupIsolatedDirs(
    t,
    "deltascope-mcp-stream-badsha-"
  );
  const archiveName = "deltascope_1.3.0_linux_amd64.tar.gz";
  const { archiveBuffer } = await createTarArchive(
    testRoot,
    archiveName,
    async (fixtureDir) => {
      await fs.writeFile(
        path.join(fixtureDir, "deltascope-mcp"),
        "#!/bin/sh\necho should-never-extract\n",
        { mode: 0o755 }
      );
    },
    ["deltascope-mcp"]
  );

  const readTarCalls = await installTarSpy(t, testRoot);
  await assert.rejects(
    () =>
      downloadAndExtractBinary({
        archiveURL: `https://example.com/${archiveName}`,
        checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_checksums.txt",
        archiveName,
        destinationPath,
        fetchImpl: async (url) => {
          if (url.endsWith(".tar.gz")) {
            return {
              ok: true,
              body: createChunkedWebStream(archiveBuffer, 128)
            };
          }
          return new Response(`${"f".repeat(64)}  ${archiveName}\n`, { status: 200 });
        }
      }),
    /checksum mismatch/i
  );

  assert.deepEqual(await readTarCalls(), []);
  assert.deepEqual(await fs.readdir(fakeTmpDir), []);
  assert.deepEqual(await fs.readdir(cacheDir), []);
});

test("downloadAndExtractBinary cleans up temporary files when a Web ReadableStream fails mid-transfer", async (t) => {
  const { fakeTmpDir, cacheDir, destinationPath } = await setupIsolatedDirs(
    t,
    "deltascope-mcp-stream-err-"
  );
  let checksumFetched = false;
  const failingStream = new ReadableStream({
    start(controller) {
      controller.enqueue(new Uint8Array([1, 2, 3, 4]));
      controller.error(new Error("simulated network reset"));
    }
  });

  await assert.rejects(
    () =>
      downloadAndExtractBinary({
        archiveURL: "https://example.com/deltascope_1.3.0_linux_amd64.tar.gz",
        checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_checksums.txt",
        archiveName: "deltascope_1.3.0_linux_amd64.tar.gz",
        destinationPath,
        fetchImpl: async (url) => {
          if (url.endsWith(".tar.gz")) {
            return { ok: true, body: failingStream };
          }
          checksumFetched = true;
          return new Response("", { status: 200 });
        }
      }),
    /simulated network reset/
  );

  assert.equal(checksumFetched, false);
  assert.deepEqual(await fs.readdir(fakeTmpDir), []);
  assert.deepEqual(await fs.readdir(cacheDir), []);
});

test("downloadAndExtractBinary extracts only deltascope-mcp from <= v1.2.1 multi-binary archives", async (t) => {
  const { testRoot, fakeTmpDir, destinationPath } = await setupIsolatedDirs(
    t,
    "deltascope-mcp-legacy-single-"
  );
  const archiveName = "deltascope_1.2.1_darwin_arm64.tar.gz";
  const { archiveBuffer, archiveSha } = await createTarArchive(
    testRoot,
    archiveName,
    async (fixtureDir) => {
      await fs.writeFile(path.join(fixtureDir, "deltascope"), "cli-binary-bytes\n", { mode: 0o755 });
      await fs.writeFile(path.join(fixtureDir, "deltascope-server"), "server-binary-bytes\n", { mode: 0o755 });
      await fs.writeFile(path.join(fixtureDir, "deltascope-mcp"), "#!/bin/sh\necho legacy-mcp\n", { mode: 0o755 });
      await fs.writeFile(path.join(fixtureDir, "unrelated-large.bin"), Buffer.alloc(256 * 1024, 0x41));
    },
    ["deltascope", "deltascope-server", "deltascope-mcp", "unrelated-large.bin"]
  );

  const readTarCalls = await installTarSpy(t, testRoot);
  const extracted = await downloadAndExtractBinary({
    archiveURL: `https://example.com/${archiveName}`,
    checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.2.1/deltascope_1.2.1_checksums.txt",
    archiveName,
    destinationPath,
    fetchImpl: async (url) => {
      if (url.endsWith(".tar.gz")) {
        return new Response(createChunkedWebStream(archiveBuffer, 1024), { status: 200 });
      }
      return new Response(`${archiveSha}  ${archiveName}\n`, { status: 200 });
    }
  });

  const tarCalls = await readTarCalls();
  assert.equal(tarCalls.length, 1);
  assert.equal(tarCalls[0].args.at(-1), "deltascope-mcp");
  assert.deepEqual(tarCalls[0].entries, ["deltascope-mcp"]);
  assert.equal(extracted.archiveChecksum, archiveSha);
  assert.equal(await fs.readFile(extracted.binaryPath, "utf8"), "#!/bin/sh\necho legacy-mcp\n");
  assert.equal((await fs.lstat(extracted.binaryPath)).isFile(), true);
  assert.deepEqual(await fs.readdir(fakeTmpDir), []);
});

test("downloadAndExtractBinary extracts >= v1.3.0 multi-call symlink archives as an executable deltascope-mcp binary", async (t) => {
  const { testRoot, fakeTmpDir, destinationPath } = await setupIsolatedDirs(
    t,
    "deltascope-mcp-multicall-"
  );
  const archiveName = "deltascope_1.3.0_darwin_arm64.tar.gz";
  const multiCallScript = "#!/bin/sh\nprintf 'argv0:%s\\n' \"$(basename \"$0\")\"\n";
  const { archiveBuffer, archiveSha } = await createTarArchive(
    testRoot,
    archiveName,
    async (fixtureDir) => {
      await fs.writeFile(path.join(fixtureDir, "deltascope"), multiCallScript, { mode: 0o755 });
      await fs.symlink("deltascope", path.join(fixtureDir, "deltascope-mcp"));
      await fs.symlink("deltascope", path.join(fixtureDir, "deltascope-server"));
      await fs.writeFile(path.join(fixtureDir, "README.md"), "# DeltaScope\n");
    },
    ["deltascope", "deltascope-mcp", "deltascope-server", "README.md"]
  );

  const readTarCalls = await installTarSpy(t, testRoot);
  const extracted = await downloadAndExtractBinary({
    archiveURL: `https://example.com/${archiveName}`,
    checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_checksums.txt",
    archiveName,
    destinationPath,
    fetchImpl: async (url) => {
      if (url.endsWith(".tar.gz")) {
        return new Response(createChunkedWebStream(archiveBuffer, 256), { status: 200 });
      }
      return new Response(`${archiveSha}  ${archiveName}\n`, { status: 200 });
    }
  });

  const tarCalls = await readTarCalls();
  assert.equal(tarCalls.length, 2);
  assert.equal(tarCalls[0].args.at(-1), "deltascope-mcp");
  assert.deepEqual(tarCalls[0].entries, ["deltascope-mcp"]);
  assert.equal(tarCalls[1].args.at(-1), "deltascope");
  assert.deepEqual(tarCalls[1].entries, ["deltascope", "deltascope-mcp"]);

  const stagedStat = await fs.lstat(extracted.binaryPath);
  assert.equal(stagedStat.isFile(), true);
  assert.equal(stagedStat.isSymbolicLink(), false);
  assert.equal((stagedStat.mode & 0o755) === 0o755, true);
  assert.equal(await fs.readFile(extracted.binaryPath, "utf8"), multiCallScript);

  await fs.rename(extracted.binaryPath, destinationPath);
  const execResult = spawnSync(destinationPath, [], { encoding: "utf8" });
  assert.equal(execResult.status, 0, execResult.stderr);
  assert.equal(execResult.stdout.trim(), "argv0:deltascope-mcp");
  assert.deepEqual(await fs.readdir(fakeTmpDir), []);
});

test("downloadAndExtractBinary rejects unexpected symlink targets fail-closed without residue", async (t) => {
  for (const maliciousTarget of [
    "../etc/passwd",
    "/etc/passwd",
    "other-bin",
    "./deltascope",
    "subdir/deltascope"
  ]) {
    await t.test(`rejects symlink target ${maliciousTarget}`, async (subtest) => {
      const { testRoot, fakeTmpDir, cacheDir, destinationPath } = await setupIsolatedDirs(
        subtest,
        "deltascope-mcp-badlink-"
      );
      const archiveName = "deltascope_1.3.0_linux_amd64.tar.gz";
      const { archiveBuffer, archiveSha } = await createTarArchive(
        testRoot,
        archiveName,
        async (fixtureDir) => {
          await fs.symlink(maliciousTarget, path.join(fixtureDir, "deltascope-mcp"));
          await fs.writeFile(path.join(fixtureDir, "deltascope"), "#!/bin/sh\necho ok\n", { mode: 0o755 });
        },
        ["deltascope-mcp", "deltascope"]
      );

      const readTarCalls = await installTarSpy(subtest, testRoot);
      await assert.rejects(
        () =>
          downloadAndExtractBinary({
            archiveURL: `https://example.com/${archiveName}`,
            checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_checksums.txt",
            archiveName,
            destinationPath,
            fetchImpl: async (url) => {
              if (url.endsWith(".tar.gz")) {
                return new Response(createChunkedWebStream(archiveBuffer, 256), { status: 200 });
              }
              return new Response(`${archiveSha}  ${archiveName}\n`, { status: 200 });
            }
          }),
        /unexpected deltascope-mcp symlink target/i
      );

      const tarCalls = await readTarCalls();
      assert.equal(tarCalls.length, 1);
      assert.equal(tarCalls[0].args.at(-1), "deltascope-mcp");
      assert.deepEqual(await fs.readdir(fakeTmpDir), []);
      assert.deepEqual(await fs.readdir(cacheDir), []);
    });
  }
});

test("downloadAndExtractBinary rejects dangling and non-file deltascope targets without residue", async (t) => {
  await t.test("rejects dangling deltascope-mcp -> deltascope symlink", async (subtest) => {
    const { testRoot, fakeTmpDir, cacheDir, destinationPath } = await setupIsolatedDirs(
      subtest,
      "deltascope-mcp-dangling-"
    );
    const archiveName = "deltascope_1.3.0_linux_amd64.tar.gz";
    const { archiveBuffer, archiveSha } = await createTarArchive(
      testRoot,
      archiveName,
      async (fixtureDir) => {
        await fs.symlink("deltascope", path.join(fixtureDir, "deltascope-mcp"));
      },
      ["deltascope-mcp"]
    );

    await assert.rejects(
      () =>
        downloadAndExtractBinary({
          archiveURL: `https://example.com/${archiveName}`,
          checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_checksums.txt",
          archiveName,
          destinationPath,
          fetchImpl: async (url) => {
            if (url.endsWith(".tar.gz")) {
              return new Response(createChunkedWebStream(archiveBuffer, 256), { status: 200 });
            }
            return new Response(`${archiveSha}  ${archiveName}\n`, { status: 200 });
          }
        }),
      /tar failed/i
    );

    assert.deepEqual(await fs.readdir(fakeTmpDir), []);
    assert.deepEqual(await fs.readdir(cacheDir), []);
  });

  await t.test("rejects chained symlink deltascope -> other-bin", async (subtest) => {
    const { testRoot, fakeTmpDir, cacheDir, destinationPath } = await setupIsolatedDirs(
      subtest,
      "deltascope-mcp-chained-"
    );
    const archiveName = "deltascope_1.3.0_linux_amd64.tar.gz";
    const { archiveBuffer, archiveSha } = await createTarArchive(
      testRoot,
      archiveName,
      async (fixtureDir) => {
        await fs.symlink("deltascope", path.join(fixtureDir, "deltascope-mcp"));
        await fs.symlink("other-bin", path.join(fixtureDir, "deltascope"));
      },
      ["deltascope-mcp", "deltascope"]
    );

    await assert.rejects(
      () =>
        downloadAndExtractBinary({
          archiveURL: `https://example.com/${archiveName}`,
          checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_checksums.txt",
          archiveName,
          destinationPath,
          fetchImpl: async (url) => {
            if (url.endsWith(".tar.gz")) {
              return new Response(createChunkedWebStream(archiveBuffer, 256), { status: 200 });
            }
            return new Response(`${archiveSha}  ${archiveName}\n`, { status: 200 });
          }
        }),
      /extracted deltascope target is not a regular file/i
    );

    assert.deepEqual(await fs.readdir(fakeTmpDir), []);
    assert.deepEqual(await fs.readdir(cacheDir), []);
  });

  await t.test("rejects directory as deltascope target", async (subtest) => {
    const { testRoot, fakeTmpDir, cacheDir, destinationPath } = await setupIsolatedDirs(
      subtest,
      "deltascope-mcp-dirtarget-"
    );
    const archiveName = "deltascope_1.3.0_linux_amd64.tar.gz";
    const { archiveBuffer, archiveSha } = await createTarArchive(
      testRoot,
      archiveName,
      async (fixtureDir) => {
        await fs.symlink("deltascope", path.join(fixtureDir, "deltascope-mcp"));
        await fs.mkdir(path.join(fixtureDir, "deltascope"));
      },
      ["deltascope-mcp", "deltascope"]
    );

    await assert.rejects(
      () =>
        downloadAndExtractBinary({
          archiveURL: `https://example.com/${archiveName}`,
          checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_checksums.txt",
          archiveName,
          destinationPath,
          fetchImpl: async (url) => {
            if (url.endsWith(".tar.gz")) {
              return new Response(createChunkedWebStream(archiveBuffer, 256), { status: 200 });
            }
            return new Response(`${archiveSha}  ${archiveName}\n`, { status: 200 });
          }
        }),
      /extracted deltascope target is not a regular file/i
    );

    assert.deepEqual(await fs.readdir(fakeTmpDir), []);
    assert.deepEqual(await fs.readdir(cacheDir), []);
  });

  await t.test("rejects directory as deltascope-mcp entry", async (subtest) => {
    const { testRoot, fakeTmpDir, cacheDir, destinationPath } = await setupIsolatedDirs(
      subtest,
      "deltascope-mcp-dirmcp-"
    );
    const archiveName = "deltascope_1.3.0_linux_amd64.tar.gz";
    const { archiveBuffer, archiveSha } = await createTarArchive(
      testRoot,
      archiveName,
      async (fixtureDir) => {
        await fs.mkdir(path.join(fixtureDir, "deltascope-mcp"));
      },
      ["deltascope-mcp"]
    );

    await assert.rejects(
      () =>
        downloadAndExtractBinary({
          archiveURL: `https://example.com/${archiveName}`,
          checksumsURL: "https://github.com/Fanduzi/DeltaScope/releases/download/v1.3.0/deltascope_1.3.0_checksums.txt",
          archiveName,
          destinationPath,
          fetchImpl: async (url) => {
            if (url.endsWith(".tar.gz")) {
              return new Response(createChunkedWebStream(archiveBuffer, 256), { status: 200 });
            }
            return new Response(`${archiveSha}  ${archiveName}\n`, { status: 200 });
          }
        }),
      /extracted deltascope-mcp is not a regular file or symlink/i
    );

    assert.deepEqual(await fs.readdir(fakeTmpDir), []);
    assert.deepEqual(await fs.readdir(cacheDir), []);
  });
});
