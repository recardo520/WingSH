#include "textflag.h"

// Signed INT8 dot products, accumulated exactly into four INT32 lanes.
// The caller checks ARMv8.2 dot-product support and a multiple-of-16 length.
TEXT ·dotSIMD(SB), NOSPLIT, $0-28
	MOVD a+0(FP), R0
	MOVD b+8(FP), R1
	MOVD n+16(FP), R2
	VEOR V0.B16, V0.B16, V0.B16
loop:
	VLD1.P 16(R0), [V1.B16]
	VLD1.P 16(R1), [V2.B16]
	WORD $0x4e829420 // SDOT V0.4S, V1.16B, V2.16B (Arm dot-product extension)
	SUBS $16, R2, R2
	BNE loop
	VADDV V0.S4, V0
	VMOV V0.S[0], R0
	MOVW R0, ret+24(FP)
	RET
