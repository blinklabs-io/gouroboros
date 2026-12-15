// LANES commitments and linear-relation proofs, following lanes/lanes.c
// in the LaV reference implementation. Field elements here use its quartic
// NTT basis and Plantard scaling.
package core

type lanesParams struct {
	B0 [7][22]Hat
	B  [9][22]Hat
}

type Commitment struct {
	T0 [7]Hat
	T  [6]Hat
}

type lanesSecret [22]Short

// LanesProof carries only what the verifier cannot recompute. The challenges
// alpha, gamma and the inner challenge c, and the masks V and V', come from
// the transcript. Seed is the last round digest from which c is sampled.
type LanesProof struct {
	TN   [3]Hat
	W    [7]Hat
	H    Hat
	Seed [32]byte
	Z    [22]Short
}

const lanesNormBound = 403616040

func lanesGenerate(pp *lanesParams, rng *prg) {
	// The public matrices have identity blocks in the quartic NTT basis.
	// Their entries are included verbatim in the outer transcript.
	var one Hat
	for i := 0; i < len(one); i += 4 {
		one[i] = 21302177
	}
	for i := range pp.B0 {
		pp.B0[i][i] = one
		sampleHatPolys(pp.B0[i][7:], rng)
	}
	for i := range pp.B {
		pp.B[i][7+i] = one
		sampleHatPolys(pp.B[i][16:], rng)
	}
}

// canonicalHat lifts a signed coefficient in (-qhat, qhat).
func canonicalHat(x int64) int64 { return x + ((x >> 63) & QHat) }

func shortNTT(s *Short) (h Hat) {
	for j, x := range s {
		h[j] = canonicalHat(int64(x))
	}
	hatNTT(&h)
	return
}

func lanesCommit(pub *Commitment, sec *lanesSecret, pp *lanesParams, m *[192]int64, rng *prg) {
	var r [22]Hat
	for i := range sec {
		sampleS1(sec[i][:], rng)
		r[i] = shortNTT(&sec[i])
	}
	for i := range pub.T0 {
		pub.T0[i] = hatB0(&pp.B0[i], &r, i)
	}
	for i := range pub.T {
		row := hatB(&pp.B[i], &r, i)
		for j := 0; j < 32; j++ {
			row[4*j] += hatConvert(canonicalHat(m[32*i+j]))
		}
		hatReduce(&row)
		pub.T[i] = row
	}
}

// linearCombination computes the transcript-weighted relation A^T*gamma
// and its right-hand side u^T*gamma, in the reference representation.
func linearCombination(a *[64][192]int64, u, gamma *[64]int64) (phi [192]int64, uGamma int64) {
	for j, g := range gamma {
		for i, v := range a[j] {
			phi[i] = hatReduceCoeff(phi[i] + hatProduct(canonicalHat(v), g))
		}
		uGamma = hatReduceCoeff(uGamma + hatProduct(canonicalHat(u[j]), g))
	}
	for i, v := range phi {
		phi[i] = hatConvert(32 * v)
	}
	return phi, hatConvert(uGamma)
}

// addLinearForm embeds each of the 192 scalars in its quartic NTT block.
func addLinearForm(acc Hat, phi *[192]int64, values *[6]Hat) Hat {
	for i := range values {
		for j, v := range values[i] {
			acc[j] += hatProduct(phi[32*i+j/4], v)
		}
	}
	hatReduce(&acc)
	return acc
}

func applyB(pp *lanesParams, x *[22]Hat) (values [6]Hat) {
	for i := range values {
		values[i] = hatB(&pp.B[i], x, i)
	}
	return
}

func responseNorm2(z []Short) int64 {
	var sum int64
	for i := range z {
		for _, coeff := range z[i] {
			x := int64(coeff)
			sum += x * x
		}
	}
	return sum
}

// lanesProve derives the inner verifier challenges from base and the
// transcript, so the prover cannot choose them.
func lanesProve(pi *LanesProof, pp *lanesParams, a *[64][192]int64, u *[64]int64, sec *lanesSecret,
	m *[192]int64, rng *prg, base [32]byte) bool {
	var g Hat
	sampleHat(g[1:], rng)
	hatNTT(&g)
	var r, yNTT [22]Hat
	var y [22]Short
	for i := range r {
		r[i] = shortNTT(&sec[i])
	}
	commitG := hatB(&pp.B[6], &r, 6)
	pi.TN[0] = hatAdd(&commitG, &g)
	for i := range y {
		sampleS2(y[i][:], rng)
		yNTT[i] = shortNTT(&y[i])
	}
	for i := range pi.W {
		pi.W[i] = hatB0(&pp.B0[i], &yNTT, i)
	}
	by := applyB(pp, &yNTT)
	var alpha [6]Hat
	var gamma [64]int64
	first := fsFirstRound(base, pi.TN[0], &pi.W, alpha[:4], gamma[:])
	var v Hat
	proveMembership(pi, &v, pp, m, &r, &yNTT, &by, &alpha)
	phi, uGamma := linearCombination(a, u, &gamma)
	pi.H = g
	for j := 0; j < 32; j++ {
		acc := pi.H[j*4] + QHat - uGamma
		for i := 0; i < 6; i++ {
			k := i*32 + j
			acc += hatProduct(phi[k], hatConvert(canonicalHat(m[k])))
		}
		pi.H[4*j] = hatReduceCoeff(acc)
	}
	vPrime := addLinearForm(hatB(&pp.B[6], &yNTT, 6), &phi, &by)
	pi.Seed = fsLastRound(first, pi.TN, pi.H, v, vPrime)
	c := fsChallenge(pi.Seed)
	for i := range pi.Z {
		pi.Z[i] = shortMul(&c, &sec[i])
		for j := range pi.Z[i] {
			pi.Z[i][j] += y[i][j]
		}
	}
	// A response beyond the bound would not verify; retry instead.
	return responseNorm2(pi.Z[:]) < lanesNormBound
}

func lanesVerify(pp *lanesParams, a *[64][192]int64, u *[64]int64, com *Commitment, pi *LanesProof, base [32]byte) bool {
	if responseNorm2(pi.Z[:]) >= lanesNormBound {
		return false
	}
	var z [22]Hat
	for i := range z {
		z[i] = shortNTT(&pi.Z[i])
	}
	c := fsChallenge(pi.Seed)
	cNTT := shortNTT(&c)
	// Recover the commitment masks from the responses.
	var w [7]Hat
	for i := range w {
		bz := hatB0(&pp.B0[i], &z, i)
		ct := hatMul(&cNTT, &com.T0[i])
		w[i] = hatSub(&bz, &ct)
	}
	var alpha [6]Hat
	var gamma [64]int64
	first := fsFirstRound(base, pi.TN[0], &w, alpha[:4], gamma[:])
	bz := applyB(pp, &z)
	v := openMembership(pi, pp, com, &cNTT, &z, &bz, &alpha)
	h := pi.H
	hatINTT(&h)
	if h[0] != 0 {
		return false
	}
	phi, uGamma := linearCombination(a, u, &gamma)
	var tau Hat
	for j := 0; j < len(tau); j += 4 {
		tau[j] = QHat - uGamma
	}
	tau = addLinearForm(tau, &phi, &com.T)
	lhs := addLinearForm(hatB(&pp.B[6], &z, 6), &phi, &bz)
	rhs := hatAdd(&tau, &pi.TN[0])
	rhs = hatSub(&rhs, &pi.H)
	rhs = hatMul(&cNTT, &rhs)
	vPrime := hatSub(&lhs, &rhs)
	return fsLastRound(first, pi.TN, pi.H, v, vPrime) == pi.Seed
}
