package javaclass

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzJavaClassRenameSemanticEquivalence(f *testing.F) {
	connectorPath := filepath.Join("..", "..", "internal", "assets", "dist", "NoOneConnector.class")
	connectorBytes, err := os.ReadFile(connectorPath)
	if err != nil {
		f.Fatalf("read fixture %s: %v", connectorPath, err)
	}
	connectorJ8Path := filepath.Join("..", "..", "internal", "assets", "dist", "NoOneConnector_j8.class")
	connectorJ8Bytes, err := os.ReadFile(connectorJ8Path)
	if err != nil {
		f.Fatalf("read fixture %s: %v", connectorJ8Path, err)
	}

	minimalClass := buildMinimalSeedClass()

	f.Add(connectorBytes, "org.apache.commons.codec.ContextAdapter", "Connector")
	f.Add(connectorJ8Bytes, "com.fasterxml.jackson.core.StreamBridge", "Bridge")
	f.Add(minimalClass, "io.netty.buffer.ByteBufHolderImpl", "Adapter")
	f.Add([]byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x3D, 0x00, 0x01}, "pkg.Target", "Filter")
	f.Add([]byte{}, "", "")

	f.Fuzz(func(t *testing.T, classBytes []byte, targetFQCN, suffix string) {
		// 1. Panic-freedom across all public classfile inspection, rename, randomize, and semantic comparison APIs.
		origMajor, origMinor, verErr := ReadClassVersion(classBytes)
		origName, nameErr := ReadClassName(classBytes)
		_, _ = RenameClass(classBytes, targetFQCN)
		_, _, _ = RandomizeClassName(classBytes, suffix)
		selfEq, selfEqErr := SemanticallyEquivalent(classBytes, classBytes)
		if selfEqErr == nil && !selfEq {
			t.Fatalf("SemanticallyEquivalent failed reflexivity on valid class %q", origName)
		}

		if verErr != nil || nameErr != nil {
			return
		}

		// 2. Semantic and version conservation on valid classfiles.
		candidateTarget := targetFQCN
		if _, vErr := validateTargetFQCN(candidateTarget); vErr != nil {
			candidateTarget = "org.springframework.web.context.RequestContextHolderAdapter"
		}

		renamed, err := RenameClass(classBytes, candidateTarget)
		if err != nil {
			return
		}

		gotMajor, gotMinor, err := ReadClassVersion(renamed)
		if err != nil {
			t.Fatalf("ReadClassVersion(renamed) failed: %v", err)
		}
		if gotMajor != origMajor || gotMinor != origMinor {
			t.Fatalf("classfile version changed across RenameClass: got %d.%d, want %d.%d", gotMajor, gotMinor, origMajor, origMinor)
		}

		gotName, err := ReadClassName(renamed)
		if err != nil || gotName != candidateTarget {
			t.Fatalf("ReadClassName(renamed) = (%q, %v), want %q", gotName, err, candidateTarget)
		}

		// Verify RandomizeClassName also conserves version and produces a readable target FQCN.
		randBytes, randFQCN, randErr := RandomizeClassName(classBytes, "Connector")
		if randErr != nil {
			t.Fatalf("RandomizeClassName failed on class accepted by RenameClass: %v", randErr)
		}
		if rMajor, rMinor, rVerErr := ReadClassVersion(randBytes); rVerErr != nil || rMajor != origMajor || rMinor != origMinor {
			t.Fatalf("RandomizeClassName version mismatch: (%d.%d, %v) want %d.%d", rMajor, rMinor, rVerErr, origMajor, origMinor)
		}
		if rName, rNameErr := ReadClassName(randBytes); rNameErr != nil || rName != randFQCN {
			t.Fatalf("RandomizeClassName name mismatch: (%q, %v) want %q", rName, rNameErr, randFQCN)
		}

		// When original FQCN is a renamable non-java.* class, renaming back must preserve exact bytecode & constant-pool semantics.
		if _, origValidErr := validateTargetFQCN(origName); origValidErr == nil && selfEqErr == nil {
			roundTripped, rtErr := RenameClass(renamed, origName)
			if rtErr != nil {
				t.Fatalf("round-trip RenameClass(%q -> %q -> %q) failed: %v", origName, candidateTarget, origName, rtErr)
			}
			eq, eqErr := SemanticallyEquivalent(classBytes, roundTripped)
			if eqErr != nil || !eq {
				t.Fatalf("round-trip RenameClass broke semantic equivalence for %q via %q: eq=%v err=%v", origName, candidateTarget, eq, eqErr)
			}
		}
	})
}

func buildMinimalSeedClass() []byte {
	// Minimal valid Java 8 (major 52.0) class `sample/Seed` extending `java/lang/Object`
	// with a CONSTANT_String literal "sample.Seed" and a self-typed field descriptor `Lsample/Seed;`.
	return []byte{
		0xCA, 0xFE, 0xBA, 0xBE,
		0x00, 0x00, 0x00, 0x34, // minor=0, major=52
		0x00, 0x0A, // constant_pool_count = 10 (entries 1..9)
		// #1 Utf8 "sample/Seed"
		0x01, 0x00, 0x0B, 's', 'a', 'm', 'p', 'l', 'e', '/', 'S', 'e', 'e', 'd',
		// #2 Class -> #1
		0x07, 0x00, 0x01,
		// #3 Utf8 "java/lang/Object"
		0x01, 0x00, 0x10, 'j', 'a', 'v', 'a', '/', 'l', 'a', 'n', 'g', '/', 'O', 'b', 'j', 'e', 'c', 't',
		// #4 Class -> #3
		0x07, 0x00, 0x03,
		// #5 String -> #9
		0x08, 0x00, 0x09,
		// #6 Utf8 "self"
		0x01, 0x00, 0x04, 's', 'e', 'l', 'f',
		// #7 Utf8 "Lsample/Seed;"
		0x01, 0x00, 0x0D, 'L', 's', 'a', 'm', 'p', 'l', 'e', '/', 'S', 'e', 'e', 'd', ';',
		// #8 Utf8 "ConstantValue"
		0x01, 0x00, 0x0D, 'C', 'o', 'n', 's', 't', 'a', 'n', 't', 'V', 'a', 'l', 'u', 'e',
		// #9 Utf8 "sample.Seed"
		0x01, 0x00, 0x0B, 's', 'a', 'm', 'p', 'l', 'e', '.', 'S', 'e', 'e', 'd',
		// access_flags = ACC_PUBLIC | ACC_SUPER (0x0021)
		0x00, 0x21,
		// this_class = #2, super_class = #4
		0x00, 0x02, 0x00, 0x04,
		// interfaces_count = 0
		0x00, 0x00,
		// fields_count = 1 (public static self: Lsample/Seed;)
		0x00, 0x01,
		0x00, 0x09, 0x00, 0x06, 0x00, 0x07, 0x00, 0x00,
		// methods_count = 0, attributes_count = 0
		0x00, 0x00, 0x00, 0x00,
	}
}

func TestRenameClassSharedStringAndClassUtf8SlotReallocation(t *testing.T) {
	// CONSTANT_Class (#2) and CONSTANT_String (#5) intentionally share Utf8 slot #1 ("sample/Seed").
	// When RenameClass appends a new Utf8 entry for #2, cf.pool reallocates from its exact initial capacity;
	// #2 must still point to the newly appended Utf8 target while #5 preserves the string literal.
	sharedPoolClass := []byte{
		0xCA, 0xFE, 0xBA, 0xBE,
		0x00, 0x00, 0x00, 0x34,
		0x00, 0x06, // entries 1..5
		// #1 Utf8 "sample/Seed"
		0x01, 0x00, 0x0B, 's', 'a', 'm', 'p', 'l', 'e', '/', 'S', 'e', 'e', 'd',
		// #2 Class -> #1
		0x07, 0x00, 0x01,
		// #3 Utf8 "java/lang/Object"
		0x01, 0x00, 0x10, 'j', 'a', 'v', 'a', '/', 'l', 'a', 'n', 'g', '/', 'O', 'b', 'j', 'e', 'c', 't',
		// #4 Class -> #3
		0x07, 0x00, 0x03,
		// #5 String -> #1 (shared with #2!)
		0x08, 0x00, 0x01,
		// access_flags, this_class=#2, super_class=#4, interfaces=0, fields=0, methods=0, attrs=0
		0x00, 0x21, 0x00, 0x02, 0x00, 0x04,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}

	renamed, err := RenameClass(sharedPoolClass, "org.example.RenamedTarget")
	if err != nil {
		t.Fatalf("RenameClass failed: %v", err)
	}
	gotName, err := ReadClassName(renamed)
	if err != nil {
		t.Fatalf("ReadClassName(renamed) failed: %v", err)
	}
	if gotName != "org.example.RenamedTarget" {
		t.Fatalf("ReadClassName(renamed) = %q, want %q (slice reallocation dropped pool update)", gotName, "org.example.RenamedTarget")
	}
}
